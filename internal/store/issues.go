package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Issue é um erro que um leitor avisou em um capítulo.
type Issue struct {
	ID        string    `json:"id"`
	ChapterID string    `json:"chapterId"`
	Title     string    `json:"title"`
	Number    string    `json:"number"`
	Kind      string    `json:"kind"`
	Page      *int      `json:"page"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"createdAt"`
}

// AddIssue recusa com ErrConflict quem passou de 10 avisos na última hora.
func (s *Store) AddIssue(ctx context.Context, userID, chapterID, kind string, page *int, note string) error {
	return clean(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		var recent int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM chapter_issues WHERE user_id = $1 AND created_at > now() - interval '1 hour'`, userID).Scan(&recent); err != nil {
			return err
		}
		if recent >= 10 {
			return ErrConflict
		}
		var id string
		return tx.QueryRow(ctx, `INSERT INTO chapter_issues (chapter_id, user_id, kind, page, note)
			SELECT id, $1, $3, $4, $5 FROM public_chapters WHERE id = $2 RETURNING id::text`, userID, chapterID, kind, page, note).Scan(&id)
	}))
}

// Com $1 vazio, todos os capítulos; com uma pessoa, só os dos grupos dela, nas obras em que eles podem publicar.
const ownChapters = `($1 = '' OR EXISTS (SELECT 1 FROM group_members m JOIN groups g ON g.id = m.group_id AND g.active
	JOIN group_works gw ON gw.group_id = g.id AND gw.work_id = c.work_id WHERE g.id = c.group_id AND m.user_id = nullif($1, '')::uuid))`

const issuesFrom = ` FROM chapter_issues i JOIN chapters c ON c.id = i.chapter_id JOIN works w ON w.id = c.work_id WHERE ` + ownChapters

// Issues junta os erros do mesmo capítulo, começando pelo capítulo que espera há mais tempo.
func (s *Store) Issues(ctx context.Context, member string) ([]Issue, error) {
	return list[Issue](ctx, s, `SELECT i.id::text, c.id::text AS chapter_id, w.title, trim_scale(c.number)::text AS number, i.kind, i.page, i.note, i.created_at`+issuesFrom+`
		ORDER BY min(i.created_at) OVER (PARTITION BY c.id), c.id, i.created_at LIMIT 500`, member)
}

// IssueChapters conta os capítulos com erro.
func (s *Store) IssueChapters(ctx context.Context, member string) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(DISTINCT c.id)`+issuesFrom, member).Scan(&n)
	return n, err
}

// ResolveIssues recebe os erros que a equipe viu, para não levar junto um que chegou depois.
func (s *Store) ResolveIssues(ctx context.Context, chapterID string, ids []string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM chapter_issues WHERE chapter_id = $1 AND id = ANY ($2::uuid[])`, chapterID, ids)
	return clean(err)
}
