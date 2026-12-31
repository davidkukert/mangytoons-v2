package store

import (
	"context"
	"math"
	"time"
)

// common são as obras que os leitores de uma obra também abriram, de 0 a 1.
type common struct {
	at     time.Time
	works  []string
	shares []float64
}

// inCommon diz que parte dos leitores de duas obras é a mesma; com menos de 3 pessoas, é acaso. A conta passa
// por todo o histórico, então vale por SimilarTTL, e só uma roda por vez: as outras visitas usam a anterior.
func (s *Store) inCommon(ctx context.Context, workID string) (common, error) {
	s.mu.Lock()
	have, ok := s.common[workID]
	s.mu.Unlock()
	if ok && time.Since(have.at) < s.SimilarTTL || !s.counting.TryLock() {
		return have, nil
	}
	defer s.counting.Unlock()
	type count struct {
		Work   string
		People int
	}
	if s.readers == nil || time.Since(s.readersAt) >= s.SimilarTTL {
		all, err := list[count](ctx, s, `SELECT c.work_id::text AS work, count(DISTINCT r.user_id)::int AS people FROM reads r JOIN chapters c ON c.id = r.chapter_id GROUP BY 1`)
		if err != nil {
			return have, err
		}
		s.readers, s.readersAt = map[string]int{}, time.Now()
		for _, c := range all {
			s.readers[c.Work] = c.People
		}
	}
	both, err := list[count](ctx, s, `SELECT c.work_id::text AS work, count(DISTINCT r.user_id)::int AS people
		FROM (SELECT DISTINCT r.user_id FROM reads r JOIN chapters c ON c.id = r.chapter_id WHERE c.work_id = $1) mine
		JOIN reads r ON r.user_id = mine.user_id JOIN chapters c ON c.id = r.chapter_id
		WHERE c.work_id <> $1 GROUP BY 1 HAVING count(DISTINCT r.user_id) >= 3`, workID)
	if err != nil {
		return have, err
	}
	have = common{at: time.Now(), works: []string{}, shares: []float64{}}
	for _, c := range both {
		a, b := max(s.readers[workID], c.People), max(s.readers[c.Work], c.People)
		have.works, have.shares = append(have.works, c.Work), append(have.shares, float64(c.People)/math.Sqrt(float64(a)*float64(b)))
	}
	s.mu.Lock()
	s.common[workID] = have
	s.mu.Unlock()
	return have, nil
}

// Similar traz até seis obras parecidas, da mais à menos parecida. Um gênero raro em comum conta mais que
// um que quase todas têm; depois pesam os autores e os leitores em comum, e o tipo só desempata. Ficam de
// fora as que a pessoa já abriu e, fora de uma obra 18+, as 18+.
func (s *Store) Similar(ctx context.Context, w *Work, userID string) ([]Work, error) {
	c, err := s.inCommon(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	return list[Work](ctx, s, `WITH shared AS (
			SELECT o.work_id, sum(ln(1 + (SELECT count(*) FROM works WHERE published)::float8 / f.works)) AS points
			FROM work_genres mine JOIN work_genres o ON o.genre = mine.genre AND o.work_id <> mine.work_id
			JOIN LATERAL (SELECT count(*) AS works FROM work_genres g JOIN works p ON p.id = g.work_id AND p.published WHERE g.genre = mine.genre) f ON f.works > 0
			WHERE mine.work_id = $1 GROUP BY o.work_id),
		together AS (SELECT * FROM unnest($7::uuid[], $8::float8[]) t(work_id, share))
		SELECT `+workFrom+`
		LEFT JOIN shared ON shared.work_id = w.id LEFT JOIN together ON together.work_id = w.id
		CROSS JOIN LATERAL (SELECT coalesce(shared.points, 0) + 4 * coalesce(together.share, 0)
			+ CASE WHEN EXISTS (SELECT 1 FROM unnest(ARRAY[w.author, w.artist]) name WHERE name <> '' AND lower(name) IN (lower($2), lower($3))) THEN 3 ELSE 0 END AS points) p
		WHERE w.id <> $1 AND w.published AND n.chapters > 0 AND p.points > 0 AND ($5 OR NOT w.adult)
		AND w.id NOT IN (SELECT c.work_id FROM reads r JOIN chapters c ON c.id = r.chapter_id WHERE r.user_id = nullif($6, '')::uuid)
		ORDER BY p.points + CASE WHEN w.kind = $4 THEN 0.5 ELSE 0 END DESC, n.latest_at DESC, w.id LIMIT 6`,
		w.ID, w.Author, w.Artist, w.Kind, w.Adult, userID, c.works, c.shares)
}
