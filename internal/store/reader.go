package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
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

// Login grava a pessoa e abre a sessão.
func (s *Store) Login(ctx context.Context, subject string, hash []byte, n Session, ttl time.Duration) error {
	_, err := s.pool.Exec(ctx, `WITH u AS (INSERT INTO users (subject, name, email) VALUES ($1, $2, $3)
			ON CONFLICT (subject) DO UPDATE SET name = excluded.name, email = excluded.email RETURNING id)
		INSERT INTO sessions (token_hash, user_id, id_token, refresh, permissions, expires_at) SELECT $4, id, $5, $6, $7, now() + $8::interval FROM u`,
		subject, n.Name, n.Email, hash, n.IDToken, n.Refresh, n.Permissions, ttl)
	return err
}

func (s *Store) Logout(ctx context.Context, hash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

// RenewSession relê as permissões quando a última leitura é mais antiga que maxAge. A linha fica presa
// durante a troca, porque o refresh token só vale uma vez.
func (s *Store) RenewSession(ctx context.Context, hash []byte, maxAge time.Duration, renew func(*Session) error) (out *Session, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sessionFrom+` FOR UPDATE OF s`, hash)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByName[Session]); err != nil {
			return err
		}
		if time.Since(out.CheckedAt) < maxAge {
			return nil // outra requisição já renovou
		}
		if err := renew(out); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE sessions SET refresh = $2, permissions = $3, checked_at = now() WHERE token_hash = $1`, hash, out.Refresh, out.Permissions)
		return err
	})
	return out, clean(err)
}

func (s *Store) InLibrary(ctx context.Context, userID, workID string) (in bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM library WHERE user_id = $1 AND work_id = $2)`, userID, workID).Scan(&in)
	return in, err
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

func (s *Store) Resumes(ctx context.Context, userID string, limit int) ([]Resume, error) {
	return s.resumes(ctx, userID, "", limit)
}

// Resume devolve nil quando não há o que continuar.
func (s *Store) Resume(ctx context.Context, userID, workID string) (*Resume, error) {
	out, err := s.resumes(ctx, userID, workID, 1)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

func (s *Store) resumes(ctx context.Context, userID, workID string, limit int) ([]Resume, error) {
	return list[Resume](ctx, s, `SELECT w.slug, w.title, w.cover, trim_scale(t.number)::text AS number, t.page, t.pages
		FROM progress p JOIN works w ON w.id = p.work_id AND w.published JOIN chapters c ON c.id = p.chapter_id
		CROSS JOIN LATERAL (
			SELECT n.number, n.pages, CASE WHEN n.id = c.id THEN least(p.page, n.pages) ELSE 1 END AS page FROM public_chapters n
			WHERE n.work_id = w.id AND (n.number > c.number OR (n.id = c.id AND p.page < n.pages)) ORDER BY n.number LIMIT 1) t
		WHERE p.user_id = $1 AND ($2 = '' OR p.work_id = nullif($2, '')::uuid) ORDER BY p.updated_at DESC LIMIT $3`, userID, workID, limit)
}

// SaveProgress guarda a página atual; na última, marca o capítulo como lido.
func (s *Store) SaveProgress(ctx context.Context, userID, chapterID string, page int) error {
	return s.exec(ctx, `WITH c AS (SELECT id, work_id, pages, least(greatest($3::int, 1), pages) AS page FROM public_chapters WHERE id = $2),
		r AS (INSERT INTO reads (user_id, chapter_id) SELECT $1, id FROM c WHERE page = pages ON CONFLICT DO NOTHING)
		INSERT INTO progress (user_id, work_id, chapter_id, page) SELECT $1, work_id, id, page FROM c
		ON CONFLICT (user_id, work_id) DO UPDATE SET chapter_id = excluded.chapter_id, page = excluded.page, updated_at = now()`, userID, chapterID, page)
}
