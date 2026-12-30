package store

import (
	"context"
	"time"
)

// Notice é um aviso: capítulos novos de uma obra em um dia, ou uma resposta a um comentário da pessoa.
type Notice struct {
	Slug     string
	Title    string
	Cover    string
	Number   string // capítulo que o aviso abre: o primeiro que a pessoa não leu, ou o da resposta
	First    string
	Last     string
	Chapters int    // 0 nas respostas
	Comment  string // id da resposta
	Nick     string
	Body     string
	Spoiler  bool
	At       *time.Time
	New      bool // chegou depois da última visita aos avisos
}

// Capítulos lidos continuam na lista, mas não contam como novidade.
const noticesFrom = `(SELECT w.slug, w.title, w.cover, trim_scale(coalesce(min(c.number) FILTER (WHERE r.user_id IS NULL), min(c.number)))::text AS number,
		trim_scale(min(c.number))::text AS first, trim_scale(max(c.number))::text AS last, count(*)::int AS chapters,
		'' AS comment, '' AS nick, '' AS body, false AS spoiler, max(c.published_at) AS at,
		bool_or(c.published_at > u.notices_seen_at AND r.user_id IS NULL) AS new
	FROM users u JOIN library b ON b.user_id = u.id AND NOT b.muted
	JOIN public_chapters c ON c.work_id = b.work_id AND c.published_at > greatest(b.added_at, now() - interval '60 days')
	JOIN works w ON w.id = c.work_id LEFT JOIN reads r ON r.user_id = u.id AND r.chapter_id = c.id
	WHERE u.id = $1 GROUP BY w.id, (c.published_at AT TIME ZONE 'America/Sao_Paulo')::date
	UNION ALL
	SELECT w.slug, w.title, w.cover, trim_scale(c.number)::text, '', '', 0, m.id::text, a.nick, m.body, m.spoiler, m.created_at, m.created_at > u.notices_seen_at
	FROM users u JOIN comments m ON m.user_id <> u.id AND m.body <> '' AND m.created_at > now() - interval '60 days'
		AND (m.reply_to = u.id OR m.parent_id IN (SELECT id FROM comments WHERE user_id = u.id))
	JOIN users a ON a.id = m.user_id JOIN public_chapters c ON c.id = m.chapter_id JOIN works w ON w.id = c.work_id
	WHERE u.id = $1) n`

// Notices traz os avisos dos últimos 60 dias, do mais novo ao mais antigo.
func (s *Store) Notices(ctx context.Context, userID string) ([]Notice, error) {
	return list[Notice](ctx, s, `SELECT * FROM `+noticesFrom+` ORDER BY at DESC, title LIMIT 100`, userID)
}

func (s *Store) NewNotices(ctx context.Context, userID string) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM `+noticesFrom+` WHERE new`, userID).Scan(&n)
	return n, err
}

func (s *Store) SeeNotices(ctx context.Context, userID string) error {
	return s.exec(ctx, `UPDATE users SET notices_seen_at = now() WHERE id = $1`, userID)
}
