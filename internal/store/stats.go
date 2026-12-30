package store

import (
	"context"
	"time"
)

// Stats são as leituras dos últimos dias, contando hoje.
type Stats struct {
	Since  *string    `json:"since"`  // primeiro dia com contagem
	Before int        `json:"before"` // leituras no mesmo número de dias, logo antes
	Days   []DayReads `json:"days"`
	Works  []WorkRead `json:"works"` // da mais lida à menos lida
}

type DayReads struct {
	Day   string `json:"day"`
	Reads int    `json:"reads"`
}

type WorkRead struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Reads    int    `json:"reads"`
	Finishes int    `json:"finishes"`
}

// Stats soma as leituras de tudo; com member, só as dos capítulos dos grupos da pessoa.
func (s *Store) Stats(ctx context.Context, member string, days int) (*Stats, error) {
	const from = ` FROM chapter_reads r JOIN chapters c ON c.id = r.chapter_id AND ` + ownChapters
	var out Stats
	var since *time.Time
	err := s.pool.QueryRow(ctx, `SELECT min(r.day), coalesce(sum(r.reads) FILTER (WHERE r.day <= `+today+` - $2::int AND r.day > `+today+` - 2 * $2::int), 0)::int`+from, member, days).Scan(&since, &out.Before)
	if err != nil {
		return nil, err
	}
	if since != nil {
		day := since.Format(time.DateOnly)
		out.Since = &day
	}
	if out.Days, err = list[DayReads](ctx, s, `SELECT d.day::text, coalesce(t.reads, 0)::int AS reads
		FROM (SELECT `+today+` - n AS day FROM generate_series(0, $2::int - 1) n) d
		LEFT JOIN (SELECT r.day, sum(r.reads) AS reads`+from+` GROUP BY r.day) t ON t.day = d.day ORDER BY d.day`, member, days); err != nil {
		return nil, err
	}
	out.Works, err = list[WorkRead](ctx, s, `SELECT w.id::text, w.title, sum(r.reads)::int AS reads, sum(r.finishes)::int AS finishes`+from+`
		JOIN works w ON w.id = c.work_id WHERE r.day > `+today+` - $2::int GROUP BY w.id HAVING sum(r.reads) > 0
		ORDER BY reads DESC, w.title LIMIT 200`, member, days)
	return &out, err
}

type ChapterStats struct {
	ID       string `json:"id"`
	Number   string `json:"number"`
	Title    string `json:"title"`
	Reads    int    `json:"reads"`
	Finishes int    `json:"finishes"`
	Previous *int   `json:"previous"` // leituras do capítulo anterior; vazio no primeiro e quando o anterior é de outro grupo
	Stopped  int    `json:"stopped"`  // pessoas com conta que abriram no período e não chegaram ao fim
	Page     *int   `json:"page"`     // página em que mais gente parou
	There    int    `json:"there"`    // quantas pararam nela
}

// WorkStats traz os capítulos publicados da obra, na ordem. Quem leu nas últimas 24 horas ainda pode continuar,
// e não conta como parada.
func (s *Store) WorkStats(ctx context.Context, member, workID string, days int) ([]ChapterStats, error) {
	return list[ChapterStats](ctx, s, `WITH all_chapters AS (
			SELECT c.id, c.number, c.title, `+ownChapters+` AS own, t.reads, t.finishes FROM public_chapters p JOIN chapters c ON c.id = p.id
			CROSS JOIN LATERAL (SELECT coalesce(sum(reads), 0)::int AS reads, coalesce(sum(finishes), 0)::int AS finishes
				FROM chapter_reads WHERE chapter_id = c.id AND day > `+today+` - $3::int) t
			WHERE c.work_id = $2),
		chapters AS (SELECT *, lag(CASE WHEN own THEN reads END) OVER (ORDER BY number) AS previous FROM all_chapters),
		stops AS (SELECT chapter_id, page, count(*)::int AS people FROM reads
			WHERE NOT done AND read_at < now() - interval '1 day' AND (read_at AT TIME ZONE 'America/Sao_Paulo')::date > `+today+` - $3::int
			AND chapter_id IN (SELECT id FROM all_chapters) GROUP BY chapter_id, page)
		SELECT c.id::text, trim_scale(c.number)::text AS number, c.title, c.reads, c.finishes, c.previous,
			coalesce((SELECT sum(people) FROM stops WHERE chapter_id = c.id), 0)::int AS stopped, m.page, coalesce(m.people, 0) AS there
		FROM chapters c LEFT JOIN LATERAL (SELECT page, people FROM stops WHERE chapter_id = c.id ORDER BY people DESC, page LIMIT 1) m ON true
		WHERE c.own ORDER BY c.number`, member, workID, days)
}
