package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/davidkukert/mangytoons-v2/internal/media"
)

type Work struct {
	ID        string     `json:"id"`
	Slug      string     `json:"slug"`
	Title     string     `json:"title"`
	AltTitles []string   `json:"altTitles"`
	Synopsis  string     `json:"synopsis"`
	Author    string     `json:"author"`
	Artist    string     `json:"artist"`
	Kind      string     `json:"kind"`
	Status    string     `json:"status"`
	Direction string     `json:"direction"`
	Adult     bool       `json:"adult"`
	Published bool       `json:"published"`
	Cover     string     `json:"cover"`
	Genres    []string   `json:"genres"`
	MangaDex  string     `json:"mangadex" db:"mangadex"` // id de lá, quando os dados foram importados
	Chapters  int        `json:"chapters"`               // publicados
	Latest    *string    `json:"latest"`                 // número do último publicado
	LatestAt  *time.Time `json:"latestAt"`
	Rating    float64    `json:"-"` // média; para mostrar, use Average
	Ratings   int        `json:"-"`
}

const workFrom = `w.id::text, w.slug, w.title, w.alt_titles, w.synopsis, w.author, w.artist, w.kind, w.status, w.direction, w.adult, w.published, w.cover, w.mangadex,
	ARRAY(SELECT g.name FROM work_genres wg JOIN genres g ON g.slug = wg.genre WHERE wg.work_id = w.id ORDER BY g.name) AS genres,
	n.chapters, l.latest, n.latest_at, s.rating, s.ratings
	FROM works w
	CROSS JOIN LATERAL (SELECT count(*)::int AS chapters, max(published_at) AS latest_at FROM public_chapters WHERE work_id = w.id) n
	CROSS JOIN LATERAL (SELECT coalesce(avg(stars), 0)::float8 AS rating, count(*)::int AS ratings FROM ratings WHERE work_id = w.id) s
	LEFT JOIN LATERAL (SELECT trim_scale(number)::text AS latest FROM public_chapters WHERE work_id = w.id ORDER BY number DESC LIMIT 1) l ON true `

type Filter struct {
	Query, Genre, Kind, Status string
	ByTitle                    bool
	ByReads                    bool   // da mais lida na semana à menos lida
	ByRating                   bool   // da melhor avaliada à pior
	Read                       bool   // só as lidas na semana
	Drafts                     bool   // inclui obras não publicadas
	Group                      string // slug: obras com capítulo publicado pelo grupo
	Member                     string // id da pessoa: só obras dos grupos dela
	Limit, Offset              int
}

func (s *Store) Works(ctx context.Context, f Filter) ([]Work, error) {
	order := `n.latest_at DESC NULLS LAST, w.created_at DESC, w.id`
	if f.ByTitle {
		order = `lower(w.title), w.id`
	} else if f.ByReads {
		order = `v.week DESC, ` + order
	} else if f.ByRating {
		// Cada obra começa com 10 notas na média do site: poucas notas altas não passam na frente de muitas.
		order = fmt.Sprintf(`s.ratings >= %d DESC, CASE WHEN s.ratings >= %[1]d
			THEN (s.rating * s.ratings + 10 * (SELECT avg(stars) FROM ratings)) / (s.ratings + 10) END DESC NULLS LAST, `, minRatings) + order
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(Fold(f.Query)) + "%"
	return list[Work](ctx, s, `SELECT `+workFrom+`
		CROSS JOIN LATERAL (SELECT coalesce(sum(r.reads), 0) AS week FROM chapter_reads r JOIN chapters c ON c.id = r.chapter_id
			WHERE $10 AND c.work_id = w.id AND r.day > `+today+` - 7) v
		WHERE (w.published OR $1) AND w.search_text LIKE $2
		AND ($3 = '' OR EXISTS (SELECT 1 FROM work_genres WHERE work_id = w.id AND genre = $3))
		AND ($4 = '' OR w.kind = $4) AND ($5 = '' OR w.status = $5)
		AND ($6 = '' OR EXISTS (SELECT 1 FROM public_chapters c JOIN groups g ON g.id = c.group_id WHERE c.work_id = w.id AND g.slug = $6))
		AND ($7 = '' OR EXISTS (SELECT 1 FROM group_works gw JOIN groups g ON g.id = gw.group_id AND g.active
			JOIN group_members m ON m.group_id = g.id WHERE gw.work_id = w.id AND m.user_id = nullif($7, '')::uuid))
		AND (NOT $11 OR v.week > 0)
		ORDER BY `+order+` LIMIT $8 OFFSET $9`, f.Drafts, like, f.Genre, f.Kind, f.Status, f.Group, f.Member, f.Limit, f.Offset, f.ByReads || f.Read, f.Read)
}

func (s *Store) WorkBySlug(ctx context.Context, slug string) (*Work, error) {
	return one[Work](ctx, s, `SELECT `+workFrom+` WHERE w.slug = $1 AND w.published`, slug)
}

func (s *Store) WorkByID(ctx context.Context, id string) (*Work, error) {
	return one[Work](ctx, s, `SELECT `+workFrom+` WHERE w.id = $1`, id)
}

// Slugs das obras publicadas, para o sitemap.
func (s *Store) Slugs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT slug FROM works WHERE published ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Imported diz quais ids do MangaDex já viraram obra: id de lá → id daqui.
func (s *Store) Imported(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT mangadex, id::text FROM works WHERE mangadex <> '' AND mangadex = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var from, to string
	_, err = pgx.ForEachRow(rows, []any{&from, &to}, func() error { out[from] = to; return nil })
	return out, err
}

// SaveWork cria a obra quando w.ID está vazio. A capa muda só por SetCover, e a origem não muda depois.
// groups são os que podem publicar nela; nil deixa como está.
func (s *Store) SaveWork(ctx context.Context, w Work, groups []string) (id string, err error) {
	if w.AltTitles == nil {
		w.AltTitles = []string{}
	}
	search := Fold(strings.Join(append([]string{w.Title, w.Author, w.Artist}, w.AltTitles...), " | "))
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		args := []any{w.Slug, w.Title, w.AltTitles, w.Synopsis, w.Author, w.Artist, w.Kind, w.Status, w.Direction, w.Adult, w.Published, search}
		if w.ID == "" {
			err = tx.QueryRow(ctx, `INSERT INTO works (slug, title, alt_titles, synopsis, author, artist, kind, status, direction, adult, published, search_text, mangadex)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id::text`, append(args, w.MangaDex)...).Scan(&id)
		} else {
			err = tx.QueryRow(ctx, `UPDATE works SET slug = $1, title = $2, alt_titles = $3, synopsis = $4, author = $5, artist = $6, kind = $7, status = $8,
				direction = $9, adult = $10, published = $11, search_text = $12, updated_at = now() WHERE id = $13 RETURNING id::text`, append(args, w.ID)...).Scan(&id)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_genres WHERE work_id = $1`, id); err != nil {
			return err
		}
		for _, name := range w.Genres {
			slug := Slug(name)
			if slug == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO genres (slug, name) VALUES ($1, $2) ON CONFLICT DO NOTHING`, slug, name); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_genres (work_id, genre) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, slug); err != nil {
				return err
			}
		}
		if groups == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM group_works WHERE work_id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO group_works (work_id, group_id) SELECT DISTINCT $1::uuid, unnest($2::uuid[])`, id, groups)
		return err
	})
	return id, clean(err)
}

func (s *Store) SetCover(ctx context.Context, id, cover string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := trashCover(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM trash WHERE key = ANY($1)`, coverKeys(cover)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE works SET cover = $2, updated_at = now() WHERE id = $1`, id, cover)
		return err
	}))
}

func (s *Store) DeleteWork(ctx context.Context, id string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := trashCover(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM works WHERE id = $1`, id)
		return err
	}))
}

func trashCover(ctx context.Context, tx pgx.Tx, id string) error {
	var old string
	if err := tx.QueryRow(ctx, `SELECT cover FROM works WHERE id = $1 FOR UPDATE`, id).Scan(&old); err != nil || old == "" {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO trash (key) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, coverKeys(old))
	return err
}

func coverKeys(cover string) (keys []string) {
	for _, width := range media.CoverWidths {
		keys = append(keys, media.CoverKey(cover, width))
	}
	return keys
}

type Genre struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Genres devolve só os que têm obra; com drafts, contam também as não publicadas.
func (s *Store) Genres(ctx context.Context, drafts bool) ([]Genre, error) {
	return list[Genre](ctx, s, `SELECT slug, name FROM genres g WHERE EXISTS
		(SELECT 1 FROM work_genres wg JOIN works w ON w.id = wg.work_id WHERE wg.genre = g.slug AND (w.published OR $1)) ORDER BY name`, drafts)
}

type Chapter struct {
	ID          string     `json:"id"`
	WorkID      string     `json:"workId"`
	GroupID     *string    `json:"groupId"`
	GroupName   *string    `json:"groupName"`
	GroupSlug   *string    `json:"-"`
	Number      string     `json:"number"`
	Title       string     `json:"title"`
	AI          bool       `json:"ai" db:"ai"` // traduzido com ajuda de IA
	PublishedAt *time.Time `json:"publishedAt"`
	Pages       int        `json:"pages"`
	Read        bool       `json:"-"`
}

// PublicChapters lista do mais novo ao mais antigo; userID vazio é visitante.
func (s *Store) PublicChapters(ctx context.Context, workID, userID string) ([]Chapter, error) {
	return list[Chapter](ctx, s, `SELECT c.id::text, c.work_id::text, c.group_id::text, g.name AS group_name, g.slug AS group_slug, trim_scale(c.number)::text AS number, c.title, c.ai, c.published_at, c.pages,
		EXISTS (SELECT 1 FROM reads r WHERE r.chapter_id = c.id AND r.user_id = nullif($2, '')::uuid AND r.done) AS read
		FROM public_chapters c LEFT JOIN groups g ON g.id = c.group_id AND g.active WHERE c.work_id = $1 ORDER BY c.number DESC`, workID, userID)
}

const chapterFrom = `SELECT c.id::text, c.work_id::text, c.group_id::text, g.name AS group_name, g.slug AS group_slug, trim_scale(c.number)::text AS number, c.title, c.ai, c.published_at,
	c.page_count AS pages, false AS read
	FROM chapters c LEFT JOIN groups g ON g.id = c.group_id `

func (s *Store) Chapters(ctx context.Context, workID string) ([]Chapter, error) {
	return list[Chapter](ctx, s, chapterFrom+`WHERE c.work_id = $1 ORDER BY c.number DESC`, workID)
}

func (s *Store) Chapter(ctx context.Context, id string) (*Chapter, error) {
	return one[Chapter](ctx, s, chapterFrom+`WHERE c.id = $1`, id)
}

func (s *Store) SaveChapter(ctx context.Context, c Chapter) (id string, err error) {
	if c.ID == "" {
		err = s.pool.QueryRow(ctx, `INSERT INTO chapters (work_id, number, title, published_at, group_id, ai) VALUES ($1, $2::text::numeric, $3, $4, $5, $6) RETURNING id::text`,
			c.WorkID, c.Number, c.Title, c.PublishedAt, c.GroupID, c.AI).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE chapters SET number = $2::text::numeric, title = $3, published_at = $4, group_id = $5, ai = $6 WHERE id = $1 RETURNING id::text`,
			c.ID, c.Number, c.Title, c.PublishedAt, c.GroupID, c.AI).Scan(&id)
	}
	return id, clean(err)
}

// ChapterPatch muda só o que vier preenchido.
type ChapterPatch struct {
	GroupID *string `json:"groupId"` // vazio tira o grupo
	AI      *bool   `json:"ai"`
	Publish *bool   `json:"publish"` // true põe no ar agora; false volta para rascunho
}

// PatchChapters muda vários capítulos de uma vez. Quem já está no ar mantém a data.
func (s *Store) PatchChapters(ctx context.Context, ids []string, p ChapterPatch) error {
	_, err := s.pool.Exec(ctx, `UPDATE chapters SET
		group_id = CASE WHEN $2::text IS NULL THEN group_id ELSE nullif($2, '')::uuid END,
		ai = coalesce($3, ai),
		published_at = CASE WHEN $4::boolean IS NULL THEN published_at WHEN $4 THEN least(published_at, now()) END
		WHERE id = ANY($1::uuid[])`, ids, p.GroupID, p.AI, p.Publish)
	return clean(err)
}

func (s *Store) DeleteChapter(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM chapters WHERE id = $1`, id)
}

type Page struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (s *Store) Pages(ctx context.Context, chapterID string) ([]Page, error) {
	return list[Page](ctx, s, `SELECT id::text, key, width, height FROM pages WHERE chapter_id = $1 ORDER BY position`, chapterID)
}

// AddPages põe as páginas no fim do capítulo e tira os arquivos delas da fila de remoção.
func (s *Store) AddPages(ctx context.Context, chapterID string, pages []media.Page) ([]Page, error) {
	out := make([]Page, len(pages))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM chapters WHERE id = $1 FOR UPDATE`, chapterID); err != nil {
			return err
		}
		keys := make([]string, len(pages))
		for i, p := range pages {
			keys[i] = p.Key
			out[i] = Page{Key: p.Key, Width: p.Width, Height: p.Height}
			if err := tx.QueryRow(ctx, `INSERT INTO pages (chapter_id, position, key, width, height)
				VALUES ($1, (SELECT coalesce(max(position), 0) + 1 FROM pages WHERE chapter_id = $1), $2, $3, $4) RETURNING id::text`,
				chapterID, p.Key, p.Width, p.Height).Scan(&out[i].ID); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM trash WHERE key = ANY($1)`, keys)
		return err
	})
	return out, clean(err)
}

// PageChapter diz de que capítulo é a página.
func (s *Store) PageChapter(ctx context.Context, id string) (chapter string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT chapter_id::text FROM pages WHERE id = $1`, id).Scan(&chapter)
	return chapter, clean(err)
}

func (s *Store) DeletePage(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM pages WHERE id = $1`, id)
}

// OrderPages exige exatamente as páginas atuais; se outra aba mudou o capítulo, devolve ErrConflict.
func (s *Store) OrderPages(ctx context.Context, chapterID string, ids []string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM chapters WHERE id = $1 FOR UPDATE`, chapterID); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pages WHERE chapter_id = $1`, chapterID).Scan(&total); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE pages p SET position = o.n FROM unnest($2::uuid[]) WITH ORDINALITY o(id, n) WHERE p.id = o.id AND p.chapter_id = $1`, chapterID, ids)
		if err != nil {
			return err
		}
		if len(ids) != total || int(tag.RowsAffected()) != total {
			return ErrConflict
		}
		return nil
	}))
}

// Fold tira acentos e maiúsculas, para a busca.
func Fold(s string) string {
	out, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s)
	if err != nil {
		out = s
	}
	return strings.ToLower(strings.TrimSpace(out))
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(s string) string { return strings.Trim(notSlug.ReplaceAllString(Fold(s), "-"), "-") }
