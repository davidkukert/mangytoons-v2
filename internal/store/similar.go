package store

import "context"

// Similar traz até seis obras parecidas, da mais à menos parecida. Um gênero raro em comum conta mais que
// um que quase todas têm; depois pesam os autores e os leitores em comum, e o tipo só desempata. Ficam de
// fora as que a pessoa já abriu e, fora de uma obra 18+, as 18+.
func (s *Store) Similar(ctx context.Context, w *Work, userID string) ([]Work, error) {
	return list[Work](ctx, s, `WITH shared AS (
			SELECT o.work_id, sum(ln(1 + (SELECT count(*) FROM works WHERE published)::float8 / f.works)) AS points
			FROM work_genres mine JOIN work_genres o ON o.genre = mine.genre AND o.work_id <> mine.work_id
			JOIN LATERAL (SELECT count(*) AS works FROM work_genres g JOIN works p ON p.id = g.work_id AND p.published WHERE g.genre = mine.genre) f ON f.works > 0
			WHERE mine.work_id = $1 GROUP BY o.work_id),
		readers AS (SELECT DISTINCT r.user_id, c.work_id FROM reads r JOIN chapters c ON c.id = r.chapter_id),
		size AS (SELECT work_id, count(*) AS people FROM readers GROUP BY work_id),
		together AS ( -- de 0 a 1: que parte dos leitores das duas é a mesma; com menos de 3 pessoas, é acaso
			SELECT o.work_id, count(*) / sqrt(max(a.people)::float8 * max(b.people)) AS share
			FROM readers mine JOIN readers o ON o.user_id = mine.user_id AND o.work_id <> mine.work_id
			JOIN size a ON a.work_id = mine.work_id JOIN size b ON b.work_id = o.work_id
			WHERE mine.work_id = $1 GROUP BY o.work_id HAVING count(*) >= 3)
		SELECT `+workFrom+`
		LEFT JOIN shared ON shared.work_id = w.id LEFT JOIN together ON together.work_id = w.id
		CROSS JOIN LATERAL (SELECT coalesce(shared.points, 0) + 4 * coalesce(together.share, 0)
			+ CASE WHEN EXISTS (SELECT 1 FROM unnest(ARRAY[w.author, w.artist]) name WHERE name <> '' AND lower(name) IN (lower($2), lower($3))) THEN 3 ELSE 0 END AS points) p
		WHERE w.id <> $1 AND w.published AND n.chapters > 0 AND p.points > 0 AND ($5 OR NOT w.adult)
		AND NOT EXISTS (SELECT 1 FROM readers WHERE user_id = nullif($6, '')::uuid AND work_id = w.id)
		ORDER BY p.points + CASE WHEN w.kind = $4 THEN 0.5 ELSE 0 END DESC, n.latest_at DESC, w.id LIMIT 6`,
		w.ID, w.Author, w.Artist, w.Kind, w.Adult, userID)
}
