package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetNick devolve ErrConflict quando o apelido já é de outra pessoa.
func (s *Store) SetNick(ctx context.Context, userID, nick string) error {
	return s.exec(ctx, `UPDATE users SET nick = $2 WHERE id = $1`, userID, nick)
}

func (s *Store) SetMuted(ctx context.Context, userID string, muted bool) error {
	return s.exec(ctx, `WITH lifted AS (DELETE FROM suspensions WHERE NOT $2 AND subject_hash = (SELECT sha256(convert_to(subject, 'UTF8')) FROM users WHERE id = $1))
		UPDATE users SET muted = $2 WHERE id = $1`, userID, muted)
}

// DeleteUser apaga tudo da pessoa aqui. As respostas de outros aos comentários dela ficam sem o texto original.
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Comentários com respostas passam para uma conta sem nome, só para manter a conversa.
		_, err := tx.Exec(ctx, `WITH ghost AS (INSERT INTO users (subject) VALUES ('') ON CONFLICT (subject) DO UPDATE SET subject = '' RETURNING id)
			UPDATE comments c SET body = '', user_id = ghost.id FROM ghost
			WHERE c.user_id = $1 AND EXISTS (SELECT 1 FROM comments r WHERE r.parent_id = c.id AND r.user_id <> $1)`, userID)
		if err != nil {
			return err
		}
		// Apagar os dados não acaba com uma suspensão: Login a encontra por aqui.
		if _, err = tx.Exec(ctx, `INSERT INTO suspensions (subject_hash) SELECT sha256(convert_to(subject, 'UTF8')) FROM users WHERE id = $1 AND muted ON CONFLICT DO NOTHING`, userID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
		return err
	}))
}

// Grupos

type Group struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Link        string `json:"link"`
	Active      bool   `json:"active"`
	Works       int    `json:"works"`
	Members     int    `json:"members"`
}

const groupFrom = `SELECT g.id::text, g.slug, g.name, g.description, g.link, g.active,
	(SELECT count(*)::int FROM group_works WHERE group_id = g.id) AS works,
	(SELECT count(*)::int FROM group_members WHERE group_id = g.id) AS members FROM groups g `

func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	return list[Group](ctx, s, groupFrom+`ORDER BY lower(g.name)`)
}

func (s *Store) GroupBySlug(ctx context.Context, slug string) (*Group, error) {
	return one[Group](ctx, s, groupFrom+`WHERE g.slug = $1 AND g.active`, slug)
}

func (s *Store) GroupByID(ctx context.Context, id string) (*Group, error) {
	return one[Group](ctx, s, groupFrom+`WHERE g.id = $1`, id)
}

// GroupsOf devolve os grupos ativos da pessoa; com workID, só os que podem publicar na obra.
func (s *Store) GroupsOf(ctx context.Context, userID, workID string) ([]Group, error) {
	return list[Group](ctx, s, groupFrom+`JOIN group_members m ON m.group_id = g.id AND m.user_id = $1 WHERE g.active
		AND ($2 = '' OR EXISTS (SELECT 1 FROM group_works WHERE group_id = g.id AND work_id = nullif($2, '')::uuid)) ORDER BY lower(g.name)`, userID, workID)
}

func (s *Store) SaveGroup(ctx context.Context, g Group) (id string, err error) {
	if g.ID == "" {
		err = s.pool.QueryRow(ctx, `INSERT INTO groups (slug, name, description, link, active) VALUES ($1, $2, $3, $4, $5) RETURNING id::text`,
			g.Slug, g.Name, g.Description, g.Link, g.Active).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE groups SET slug = $1, name = $2, description = $3, link = $4, active = $5 WHERE id = $6 RETURNING id::text`,
			g.Slug, g.Name, g.Description, g.Link, g.Active, g.ID).Scan(&id)
	}
	return id, clean(err)
}

func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM groups WHERE id = $1`, id)
}

type Member struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (s *Store) Members(ctx context.Context, groupID string) ([]Member, error) {
	return list[Member](ctx, s, `SELECT u.id::text, u.name, u.email FROM group_members m JOIN users u ON u.id = m.user_id WHERE m.group_id = $1 ORDER BY lower(u.name)`, groupID)
}

// AddMember procura pelo e-mail; ErrNotFound quer dizer que a pessoa ainda não entrou no site.
func (s *Store) AddMember(ctx context.Context, groupID, email string) error {
	var found bool
	err := s.pool.QueryRow(ctx, `WITH u AS (SELECT id FROM users WHERE lower(email) = lower($2) AND email <> ''),
		i AS (INSERT INTO group_members (group_id, user_id) SELECT $1, id FROM u ON CONFLICT DO NOTHING)
		SELECT EXISTS (SELECT 1 FROM u)`, groupID, email).Scan(&found)
	if err == nil && !found {
		return ErrNotFound
	}
	return clean(err)
}

func (s *Store) RemoveMember(ctx context.Context, groupID, userID string) error {
	return s.exec(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
}

// WorkGroups devolve os ids dos grupos que podem publicar na obra.
func (s *Store) WorkGroups(ctx context.Context, workID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT group_id::text FROM group_works WHERE work_id = $1`, workID)
	if err != nil {
		return nil, clean(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, clean(err)
}

// Comentários

type Comment struct {
	ID        string    `json:"id"`
	ParentID  *string   `json:"-"`
	UserID    string    `json:"userId"`
	Nick      string    `json:"nick"`
	Body      string    `json:"body"`
	Spoiler   bool      `json:"spoiler"`
	CreatedAt time.Time `json:"createdAt"`
	Replies   []Comment `json:"-" db:"-"`
}

// When existe para os modelos de página, que formatam datas a partir de ponteiros.
func (c Comment) When() *time.Time { return &c.CreatedAt }

// Comments traz as conversas da mais nova à mais antiga, com as respostas na ordem em que chegaram.
func (s *Store) Comments(ctx context.Context, chapterID string) ([]Comment, error) {
	all, err := list[Comment](ctx, s, `SELECT c.id::text, c.parent_id::text, c.user_id::text, u.nick, c.body, c.spoiler, c.created_at
		FROM comments c JOIN users u ON u.id = c.user_id WHERE c.chapter_id = $1
		AND (c.parent_id IS NOT NULL OR c.id IN (SELECT id FROM comments WHERE chapter_id = $1 AND parent_id IS NULL ORDER BY created_at DESC LIMIT 200))
		ORDER BY c.parent_id IS NOT NULL, CASE WHEN c.parent_id IS NULL THEN c.created_at END DESC, c.created_at`, chapterID)
	if err != nil {
		return nil, err
	}
	top, at := []Comment{}, map[string]int{}
	for _, c := range all {
		if c.ParentID == nil {
			at[c.ID] = len(top)
			top = append(top, c)
		} else if i, ok := at[*c.ParentID]; ok {
			top[i].Replies = append(top[i].Replies, c)
		}
	}
	return top, nil
}

// AddComment recusa com ErrConflict quem passou de 5 comentários no último minuto. Uma resposta a outra
// resposta entra na mesma conversa, e quem a escreveu recebe o aviso.
func (s *Store) AddComment(ctx context.Context, userID, chapterID, parentID, body string, spoiler bool) (id string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		var recent int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM comments WHERE user_id = $1 AND created_at > now() - interval '1 minute'`, userID).Scan(&recent); err != nil {
			return err
		}
		if recent >= 5 {
			return ErrConflict
		}
		return tx.QueryRow(ctx, `INSERT INTO comments (chapter_id, parent_id, reply_to, user_id, body, spoiler)
			SELECT c.id, coalesce(p.parent_id, p.id), p.user_id, $1, $4, $5 FROM public_chapters c LEFT JOIN comments p ON p.id = nullif($3, '')::uuid AND p.chapter_id = c.id
			WHERE c.id = $2 AND ($3 = '' OR p.id IS NOT NULL) RETURNING id::text`, userID, chapterID, parentID, body, spoiler).Scan(&id)
	})
	return id, clean(err)
}

// DeleteComment apaga; com respostas, só o texto. onlyUser vazio é a moderação.
func (s *Store) DeleteComment(ctx context.Context, id, onlyUser string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var replies bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM comments WHERE parent_id = c.id) FROM comments c
			WHERE c.id = $1 AND ($2 = '' OR c.user_id = nullif($2, '')::uuid) FOR UPDATE`, id, onlyUser).Scan(&replies)
		if err != nil {
			return err
		}
		if !replies {
			_, err = tx.Exec(ctx, `DELETE FROM comments WHERE id = $1`, id)
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM reports WHERE comment_id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE comments SET body = '' WHERE id = $1`, id)
		return err
	}))
}

// Listas

type List struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Nick        string    `json:"nick"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Public      bool      `json:"public"`
	Hidden      bool      `json:"hidden"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Works       int       `json:"works"`
	Covers      []string  `json:"-"`
	Has         bool      `json:"-"` // contém a obra consultada em ListsOf
}

const listFrom = `l.id::text, l.user_id::text, u.nick, l.title, l.description, l.public, l.hidden OR u.muted AS hidden, l.updated_at,
	(SELECT count(*)::int FROM list_works x JOIN works w ON w.id = x.work_id AND w.published WHERE x.list_id = l.id) AS works,
	ARRAY(SELECT w.cover FROM list_works x JOIN works w ON w.id = x.work_id AND w.published WHERE x.list_id = l.id AND w.cover <> '' ORDER BY x.added_at LIMIT 3) AS covers`

func (s *Store) ListsOf(ctx context.Context, userID, workID string) ([]List, error) {
	return list[List](ctx, s, `SELECT `+listFrom+`, EXISTS (SELECT 1 FROM list_works WHERE list_id = l.id AND work_id = nullif($2, '')::uuid) AS has
		FROM lists l JOIN users u ON u.id = l.user_id WHERE l.user_id = $1 ORDER BY l.updated_at DESC`, userID, workID)
}

func (s *Store) PublicLists(ctx context.Context, limit int) ([]List, error) {
	return list[List](ctx, s, `SELECT * FROM (SELECT `+listFrom+`, false AS has FROM lists l JOIN users u ON u.id = l.user_id WHERE l.public AND NOT l.hidden AND NOT u.muted) t
		WHERE works > 0 ORDER BY updated_at DESC LIMIT $1`, limit)
}

func (s *Store) List(ctx context.Context, id string) (*List, error) {
	return one[List](ctx, s, `SELECT `+listFrom+`, false AS has FROM lists l JOIN users u ON u.id = l.user_id WHERE l.id = $1`, id)
}

func (s *Store) ListWorks(ctx context.Context, id string) ([]Work, error) {
	return list[Work](ctx, s, `SELECT `+workFrom+` JOIN list_works x ON x.work_id = w.id AND x.list_id = $1 WHERE w.published ORDER BY x.added_at`, id)
}

const MaxLists = 50

// SaveList cria com l.ID vazio e devolve ErrConflict quando a pessoa já tem listas demais.
func (s *Store) SaveList(ctx context.Context, l List) (id string, err error) {
	if l.ID != "" {
		err = s.pool.QueryRow(ctx, `UPDATE lists SET title = $3, description = $4, public = $5, updated_at = now() WHERE id = $1 AND user_id = $2 RETURNING id::text`,
			l.ID, l.UserID, l.Title, l.Description, l.Public).Scan(&id)
		return id, clean(err)
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO lists (user_id, title, description, public) SELECT $1, $2, $3, $4
		WHERE (SELECT count(*) FROM lists WHERE user_id = $1) < $5 RETURNING id::text`, l.UserID, l.Title, l.Description, l.Public, MaxLists).Scan(&id)
	if err = clean(err); err == ErrNotFound {
		err = ErrConflict
	}
	return id, err
}

func (s *Store) DeleteList(ctx context.Context, id, userID string) error {
	return s.exec(ctx, `DELETE FROM lists WHERE id = $1 AND user_id = $2`, id, userID)
}

// SetInLists deixa a obra exatamente nas listas informadas, entre as da própria pessoa.
func (s *Store) SetInLists(ctx context.Context, userID, workID string, lists []string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM list_works x USING lists l WHERE l.id = x.list_id AND l.user_id = $1 AND x.work_id = $2 AND NOT l.id = ANY ($3::uuid[])`, userID, workID, lists)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `WITH n AS (INSERT INTO list_works (list_id, work_id) SELECT id, $2 FROM lists WHERE user_id = $1 AND id = ANY ($3::uuid[]) ON CONFLICT DO NOTHING RETURNING list_id)
			UPDATE lists SET updated_at = now() WHERE id IN (SELECT list_id FROM n)`, userID, workID, lists)
		return err
	}))
}

func (s *Store) RemoveFromList(ctx context.Context, userID, listID, workID string) error {
	return s.exec(ctx, `DELETE FROM list_works x USING lists l WHERE l.id = x.list_id AND l.user_id = $1 AND l.id = $2 AND x.work_id = $3`, userID, listID, workID)
}

// Moderação

func (s *Store) ReportComment(ctx context.Context, userID, id string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO reports (user_id, comment_id) SELECT $1, id FROM comments WHERE id = $2 AND body <> '' ON CONFLICT DO NOTHING`, userID, id)
	return clean(err)
}

func (s *Store) ReportList(ctx context.Context, userID, id string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO reports (user_id, list_id) SELECT $1, id FROM lists WHERE id = $2 AND public AND NOT hidden ON CONFLICT DO NOTHING`, userID, id)
	return clean(err)
}

// Reported é um item denunciado: comentário ou lista.
type Reported struct {
	Kind    string `json:"kind"` // comment ou list
	ID      string `json:"id"`
	UserID  string `json:"userId"`
	Nick    string `json:"nick"`
	Muted   bool   `json:"muted"`
	Text    string `json:"text"`
	Where   string `json:"where"`
	URL     string `json:"url"`
	Reports int    `json:"reports"`
}

func (s *Store) Queue(ctx context.Context) ([]Reported, error) {
	return list[Reported](ctx, s, `SELECT 'comment' AS kind, c.id::text, u.id::text AS user_id, u.nick, u.muted, c.body AS text,
			w.title || ', capítulo ' || trim_scale(ch.number) AS "where", '/obras/' || w.slug || '/' || trim_scale(ch.number) || '#c-' || c.id AS url, r.n AS reports
		FROM (SELECT comment_id, count(*)::int AS n FROM reports WHERE comment_id IS NOT NULL GROUP BY 1) r
		JOIN comments c ON c.id = r.comment_id JOIN users u ON u.id = c.user_id JOIN chapters ch ON ch.id = c.chapter_id JOIN works w ON w.id = ch.work_id
		UNION ALL
		SELECT 'list', l.id::text, u.id::text, u.nick, u.muted, concat_ws(E'\n', l.title, nullif(l.description, '')), 'Lista', '/listas/' || l.id, r.n
		FROM (SELECT list_id, count(*)::int AS n FROM reports WHERE list_id IS NOT NULL GROUP BY 1) r
		JOIN lists l ON l.id = r.list_id JOIN users u ON u.id = l.user_id
		ORDER BY reports DESC LIMIT 200`)
}

// Muted lista quem está impedido de comentar.
func (s *Store) Muted(ctx context.Context) ([]Member, error) {
	return list[Member](ctx, s, `SELECT id::text, coalesce(nullif(nick, ''), 'Sem apelido') AS name, email FROM users WHERE muted ORDER BY lower(nick)`)
}

// Dismiss encerra as denúncias e mantém o item.
func (s *Store) Dismiss(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM reports WHERE comment_id = $1 OR list_id = $1`, id)
}

func (s *Store) HideList(ctx context.Context, id string) error {
	if err := s.exec(ctx, `UPDATE lists SET hidden = true WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM reports WHERE list_id = $1`, id)
	return err
}
