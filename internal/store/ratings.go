package store

import (
	"context"
	"fmt"
	"strings"
)

// minRatings é de quantas notas a média precisa para aparecer: com menos, uma pessoa só decidiria.
const minRatings = 5

// Average é a média para mostrar, como "4,6", ou vazio enquanto há poucas notas.
func (w Work) Average() string {
	if w.Ratings < minRatings {
		return ""
	}
	return strings.Replace(fmt.Sprintf("%.1f", w.Rating), ".", ",", 1)
}

// Rated devolve a nota da pessoa (0 sem nota) e se ela pode dar uma, o que exige ter aberto um capítulo.
func (s *Store) Rated(ctx context.Context, userID, workID string) (stars int, can bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT coalesce((SELECT stars FROM ratings WHERE user_id = $1 AND work_id = $2), 0)::int,
		EXISTS (SELECT 1 FROM reads r JOIN chapters c ON c.id = r.chapter_id WHERE r.user_id = $1 AND c.work_id = $2)`, userID, workID).Scan(&stars, &can)
	return stars, can || stars > 0, clean(err)
}

// Rate grava a nota; ErrNotFound quer dizer que a pessoa não abriu nenhum capítulo da obra.
func (s *Store) Rate(ctx context.Context, userID, workID string, stars int) error {
	return s.exec(ctx, `INSERT INTO ratings (user_id, work_id, stars) SELECT $1, w.id, $3 FROM works w WHERE w.id = $2 AND w.published
		AND (EXISTS (SELECT 1 FROM ratings WHERE user_id = $1 AND work_id = w.id)
			OR EXISTS (SELECT 1 FROM reads r JOIN chapters c ON c.id = r.chapter_id WHERE r.user_id = $1 AND c.work_id = w.id))
		ON CONFLICT (user_id, work_id) DO UPDATE SET stars = excluded.stars, updated_at = now()`, userID, workID, stars)
}

func (s *Store) Unrate(ctx context.Context, userID, workID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ratings WHERE user_id = $1 AND work_id = $2`, userID, workID)
	return clean(err)
}
