// Package store guarda tudo no PostgreSQL.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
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

type Store struct {
	pool *pgxpool.Pool

	SimilarTTL time.Duration // por quanto tempo vale a conta dos leitores em comum
	mu         sync.Mutex
	counting   sync.Mutex
	common     map[string]common
	readers    map[string]int // pessoas que abriram cada obra
	readersAt  time.Time
}

func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = max(cfg.MaxConns, 10) // o padrão, de 4 em uma VPS pequena, enche com poucas consultas lentas
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{pool: pool, SimilarTTL: time.Hour, common: map[string]common{}}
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
	case errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "22P02" || pg.Code == "22021"): // referência ou uuid inexistente, ou um endereço com bytes inválidos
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

// maxFailures encerra a limpeza quando o armazenamento parece fora do ar.
const maxFailures = 20

// Cleanup apaga sessões vencidas, marcas de leitura de outros dias e os arquivos sem uso há mais de uma hora.
// Um arquivo que não sai vai para o fim da fila e não segura os outros.
func (s *Store) Cleanup(ctx context.Context, remove func(ctx context.Context, key string) error) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM read_marks WHERE day < `+today); err != nil {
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
	var failed []error
	for _, key := range keys {
		if err := remove(ctx, key); err != nil {
			if failed = append(failed, fmt.Errorf("%s: %w", key, err)); ctx.Err() != nil || len(failed) == maxFailures {
				break
			}
			if _, err := s.pool.Exec(ctx, `UPDATE trash SET created_at = now() WHERE key = $1`, key); err != nil {
				return err
			}
			continue
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM trash WHERE key = $1`, key); err != nil {
			return err
		}
	}
	return errors.Join(failed...)
}
