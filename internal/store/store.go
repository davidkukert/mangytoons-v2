// Package store guarda tudo no PostgreSQL.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

var (
	ErrNotFound = errors.New("não encontrado")
	ErrConflict = errors.New("já existe")
)

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	s := &Store{pool}
	// No primeiro deploy, o banco pode ainda estar subindo.
	for wait := time.Second; ; wait *= 2 {
		if err = s.Ping(ctx); err == nil {
			return s, nil
		}
		if wait > 8*time.Second {
			pool.Close()
			return nil, fmt.Errorf("conectar ao PostgreSQL: %w", err)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		}
	}
}

func (s *Store) Close()                         { s.pool.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate roda ao iniciar, com a versão anterior ainda no ar: uma migração não pode quebrá-la.
func (s *Store) Migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(469853628281)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		names, err := fs.Glob(migrations, "migrations/*.sql")
		if err != nil {
			return err
		}
		for _, name := range names {
			tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			body, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	})
}

// clean traduz os erros do banco que quem chama sabe tratar.
func clean(err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case errors.As(err, &pg) && pg.Code == "23505":
		return ErrConflict
	case errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "22P02"): // referência ou uuid inexistente
		return ErrNotFound
	}
	return err
}

func (s *Store) exec(ctx context.Context, sql string, args ...any) error {
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return clean(err)
}

func list[T any](ctx context.Context, s *Store, sql string, args ...any) ([]T, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, clean(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	if out == nil {
		out = []T{}
	}
	return out, clean(err)
}

func one[T any](ctx context.Context, s *Store, sql string, args ...any) (*T, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, clean(err)
	}
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByName[T])
	return out, clean(err)
}

// Trash põe arquivos na fila de remoção.
func (s *Store) Trash(ctx context.Context, keys ...string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO trash (key) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, keys)
	return err
}

// Cleanup apaga sessões vencidas e os arquivos sem uso há mais de uma hora.
func (s *Store) Cleanup(ctx context.Context, remove func(ctx context.Context, key string) error) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT key FROM trash WHERE created_at < now() - interval '1 hour' ORDER BY created_at LIMIT 5000`)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := remove(ctx, key); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM trash WHERE key = $1`, key); err != nil {
			return err
		}
	}
	return nil
}
