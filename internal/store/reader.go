package store

import (
	"context"
	"errors"
	"time"
)

type Session struct {
	UserID      string
	Name        string
	Email       string
	Nick        string
	Muted       bool
	IDToken     []byte
	Refresh     []byte
	Permissions []string
	CheckedAt   time.Time
}

const sessionFrom = `SELECT u.id::text AS user_id, u.name, u.email, u.nick, u.muted, s.id_token, s.refresh, s.permissions, s.checked_at
	FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = $1 AND s.expires_at > now()`

func (s *Store) Session(ctx context.Context, hash []byte) (*Session, error) {
	return one[Session](ctx, s, sessionFrom, hash)
}

// Login grava a pessoa e abre a sessão. Quem apagou os dados suspenso volta suspenso.
func (s *Store) Login(ctx context.Context, subject string, hash []byte, n Session, ttl time.Duration) error {
	_, err := s.pool.Exec(ctx, `WITH u AS (INSERT INTO users (subject, name, email, muted)
			SELECT $1, $2, $3, EXISTS (SELECT 1 FROM suspensions WHERE subject_hash = sha256(convert_to($1, 'UTF8')))
			ON CONFLICT (subject) DO UPDATE SET name = excluded.name, email = excluded.email RETURNING id)
		INSERT INTO sessions (token_hash, user_id, id_token, refresh, permissions, expires_at) SELECT $4, id, $5, $6, $7, now() + $8::interval FROM u`,
		subject, n.Name, n.Email, hash, n.IDToken, n.Refresh, n.Permissions, ttl)
	return err
}

func (s *Store) Logout(ctx context.Context, hash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

// renewTime é o prazo de uma renovação, com folga para as chamadas ao Tifaages.
const renewTime = time.Minute

// RenewSession relê as permissões quando a última leitura é mais antiga que maxAge. Uma requisição reserva a
// sessão e as outras esperam, porque o refresh token só vale uma vez. Nenhuma conexão com o banco fica presa
// enquanto o Tifaages responde, e a troca vai até o fim mesmo que o navegador desista: o token novo não pode
// se perder. Se renew falhar depois da troca, o token que ele deixou na sessão também é guardado.
func (s *Store) RenewSession(ctx context.Context, hash []byte, maxAge time.Duration, renew func(context.Context, *Session) error) (*Session, error) {
	var out *Session
	for {
		var err error
		if out, err = s.Session(ctx, hash); err != nil {
			return nil, err
		}
		if time.Since(out.CheckedAt) < maxAge {
			return out, nil // outra requisição já renovou
		}
		err = s.pool.QueryRow(ctx, `UPDATE sessions SET renewing_until = now() + $3::interval
			WHERE token_hash = $1 AND checked_at = $2 AND (renewing_until IS NULL OR renewing_until < now()) RETURNING refresh`, hash, out.CheckedAt, renewTime).Scan(&out.Refresh)
		if err == nil {
			break
		}
		if err = clean(err); err != ErrNotFound {
			return nil, err
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewTime)
	defer cancel()
	failed := renew(ctx, out)
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET refresh = $2, renewing_until = NULL, permissions = CASE WHEN $4 THEN $3 ELSE permissions END,
		checked_at = CASE WHEN $4 THEN now() ELSE checked_at END WHERE token_hash = $1`, hash, out.Refresh, out.Permissions, failed == nil)
	return out, errors.Join(failed, err)
}

// Following diz se a pessoa segue a obra, que é o mesmo que ter na biblioteca, e se desligou os avisos dela.
func (s *Store) Following(ctx context.Context, userID, workID string) (in, muted bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) > 0, coalesce(bool_or(muted), false) FROM library WHERE user_id = $1 AND work_id = $2`, userID, workID).Scan(&in, &muted)
	return in, muted, err
}

func (s *Store) MuteWork(ctx context.Context, userID, workID string, muted bool) error {
	return s.exec(ctx, `UPDATE library SET muted = $3 WHERE user_id = $1 AND work_id = $2`, userID, workID, muted)
}

func (s *Store) SetLibrary(ctx context.Context, userID, workID string, in bool) error {
	sql := `DELETE FROM library WHERE user_id = $1 AND work_id = $2`
	if in {
		sql = `INSERT INTO library (user_id, work_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	}
	_, err := s.pool.Exec(ctx, sql, userID, workID)
	return clean(err)
}

func (s *Store) Library(ctx context.Context, userID string) ([]Work, error) {
	return list[Work](ctx, s, `SELECT `+workFrom+` JOIN library b ON b.work_id = w.id AND b.user_id = $1
		WHERE w.published ORDER BY n.latest_at DESC NULLS LAST, b.added_at DESC`, userID)
}

// Resume é o próximo ponto de leitura de uma obra: a página onde parou ou o capítulo seguinte ao que terminou.
type Resume struct {
	Slug   string
	Title  string
	Cover  string
	Number string
	Page   int
	Pages  int
}

// Resumes traz as obras lidas há menos tempo; com works, só as obras com esses ids.
func (s *Store) Resumes(ctx context.Context, userID string, limit int, works ...string) ([]Resume, error) {
	return list[Resume](ctx, s, `SELECT w.slug, w.title, w.cover, trim_scale(t.number)::text AS number, t.page, t.pages
		FROM (SELECT DISTINCT ON (c.work_id) c.work_id, c.id, c.number, r.page, r.read_at FROM reads r JOIN chapters c ON c.id = r.chapter_id
			WHERE r.user_id = $1 AND ($2::text[] IS NULL OR c.work_id::text = ANY($2)) ORDER BY c.work_id, r.read_at DESC, c.number DESC) p
		JOIN works w ON w.id = p.work_id AND w.published
		CROSS JOIN LATERAL (
			SELECT n.number, n.pages, CASE WHEN n.id = p.id THEN least(p.page, n.pages) ELSE 1 END AS page FROM public_chapters n
			WHERE n.work_id = w.id AND (n.number > p.number OR (n.id = p.id AND p.page < n.pages)) ORDER BY n.number LIMIT 1) t
		ORDER BY p.read_at DESC LIMIT $3`, userID, works, limit)
}

// Resume devolve nil quando não há o que continuar.
func (s *Store) Resume(ctx context.Context, userID, workID string) (*Resume, error) {
	out, err := s.Resumes(ctx, userID, 1, workID)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// SaveProgress guarda a página atual no histórico; na última, marca o capítulo como lido.
func (s *Store) SaveProgress(ctx context.Context, userID, chapterID string, page int) error {
	return s.exec(ctx, `INSERT INTO reads (user_id, chapter_id, page, done)
		SELECT $1, id, least(greatest($3::int, 1), pages), $3 >= pages FROM public_chapters WHERE id = $2
		ON CONFLICT (user_id, chapter_id) DO UPDATE SET page = excluded.page, done = reads.done OR excluded.done, read_at = now()`, userID, chapterID, page)
}

// Visit é um capítulo que a pessoa abriu.
type Visit struct {
	ChapterID string
	Slug      string
	Title     string
	Cover     string
	Number    string
	Page      int
	Pages     int
	ReadAt    *time.Time
}

func (s *Store) History(ctx context.Context, userID string, limit, offset int) ([]Visit, error) {
	return list[Visit](ctx, s, `SELECT c.id::text AS chapter_id, w.slug, w.title, w.cover, trim_scale(c.number)::text AS number, least(r.page, c.pages) AS page, c.pages, r.read_at
		FROM reads r JOIN public_chapters c ON c.id = r.chapter_id JOIN works w ON w.id = c.work_id
		WHERE r.user_id = $1 ORDER BY r.read_at DESC, c.number DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
}

// ForgetHistory tira um capítulo do histórico, ou todos com chapterID vazio. O ponto de continuar e a marca de lido vão junto.
func (s *Store) ForgetHistory(ctx context.Context, userID, chapterID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM reads WHERE user_id = $1 AND ($2 = '' OR chapter_id = nullif($2, '')::uuid)`, userID, chapterID)
	return clean(err)
}

const today = `(now() AT TIME ZONE 'America/Sao_Paulo')::date`

// CountRead soma uma leitura do capítulo no dia de hoje; com finish, uma chegada à última página. Cada pessoa
// conta uma vez por dia em cada capítulo; sem userID, conta sempre.
func (s *Store) CountRead(ctx context.Context, userID, chapterID string, finish bool) error {
	var found bool
	err := s.pool.QueryRow(ctx, `WITH c AS (SELECT id FROM public_chapters WHERE id = $2),
		mark AS (INSERT INTO read_marks (user_id, chapter_id, day, finish) SELECT nullif($1, '')::uuid, id, `+today+`, $3 FROM c WHERE $1 <> '' ON CONFLICT DO NOTHING RETURNING 1),
		total AS (INSERT INTO chapter_reads (chapter_id, day, reads, finishes)
			SELECT id, `+today+`, (NOT $3)::int, $3::int FROM c WHERE $1 = '' OR EXISTS (SELECT 1 FROM mark)
			ON CONFLICT (chapter_id, day) DO UPDATE SET reads = chapter_reads.reads + excluded.reads, finishes = chapter_reads.finishes + excluded.finishes)
		SELECT EXISTS (SELECT 1 FROM c)`, userID, chapterID, finish).Scan(&found)
	if err == nil && !found {
		return ErrNotFound
	}
	return clean(err)
}
