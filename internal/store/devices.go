package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// PushKey devolve a chave que identifica o site nos serviços de push. A primeira gravada vale para sempre.
func (s *Store) PushKey(ctx context.Context, fresh []byte) (key []byte, err error) {
	if _, err := s.pool.Exec(ctx, `INSERT INTO push_key (private) VALUES ($1) ON CONFLICT DO NOTHING`, fresh); err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT private FROM push_key`).Scan(&key)
	return key, err
}

// Device é um navegador que recebe avisos.
type Device struct {
	ID       string
	Endpoint string
	P256dh   []byte
	Auth     []byte
	Chapters bool
	Replies  bool
}

func (s *Store) Device(ctx context.Context, userID, id string) (*Device, error) {
	return one[Device](ctx, s, `SELECT id::text, endpoint, p256dh, auth, chapters, replies FROM devices WHERE id = $2 AND user_id = $1`, userID, id)
}

// SaveDevice liga o aparelho à pessoa. Cada pessoa fica com os 10 mais recentes.
func (s *Store) SaveDevice(ctx context.Context, userID string, d Device) (id string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// O navegador pode trocar o endereço: o antigo do mesmo aparelho sai.
		if d.ID != "" {
			if _, err := tx.Exec(ctx, `DELETE FROM devices WHERE id::text = $1 AND endpoint <> $2`, d.ID, d.Endpoint); err != nil {
				return err
			}
		}
		// Se o aparelho era de outra pessoa, o que estava na fila era para ela.
		if _, err := tx.Exec(ctx, `DELETE FROM devices WHERE endpoint = $1 AND user_id <> $2`, d.Endpoint, userID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO devices (user_id, endpoint, p256dh, auth, chapters, replies) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (endpoint) DO UPDATE SET user_id = $1, p256dh = $3, auth = $4, chapters = $5, replies = $6, updated_at = now() RETURNING id::text`,
			userID, d.Endpoint, d.P256dh, d.Auth, d.Chapters, d.Replies).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM devices WHERE id IN (SELECT id FROM devices WHERE user_id = $1 ORDER BY updated_at DESC OFFSET 10)`, userID)
		return err
	})
	return id, clean(err)
}

func (s *Store) DropDevice(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM devices WHERE id::text = $1`, id)
	return err
}

// PushEvent é uma novidade para um aparelho: capítulos de uma obra ou uma resposta.
type PushEvent struct {
	Device   string
	Slug     string
	Title    string
	Adult    bool
	Number   string // primeiro capítulo não lido, ou o da resposta
	Last     string
	Chapters int    // 0 nas respostas
	Comment  string // id da resposta
	Nick     string
	Body     string
	Spoiler  bool
}

// DropForeignDevice desliga o aparelho se ele ainda era de outra pessoa.
func (s *Store) DropForeignDevice(ctx context.Context, id, subject string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM devices WHERE id::text = $1 AND user_id <> (SELECT id FROM users WHERE subject = $2)`, id, subject)
	return clean(err)
}

// Só recebe avisos quem ainda tem uma sessão aberta em algum lugar.
const signedDevice = ` AND EXISTS (SELECT 1 FROM sessions WHERE user_id = d.user_id AND expires_at > now())`

// QueuePushes põe na fila o que há de novo. Os capítulos esperam 10 minutos sem outro na mesma obra, para
// um envio em massa virar um aviso só, mas nunca mais de uma hora. Marcar e pôr na fila é uma transação:
// com duas versões do site no ar, cada novidade entra uma vez.
func (s *Store) QueuePushes(ctx context.Context, compose func(PushEvent) string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM pushes WHERE created_at < now() - interval '1 day' OR (tries >= 5 AND due < now())`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH ready AS (
				SELECT c.work_id FROM chapters c JOIN public_chapters p ON p.id = c.id WHERE NOT c.pushed GROUP BY c.work_id
				HAVING max(c.published_at) <= now() - interval '10 minutes' OR min(c.published_at) <= now() - interval '1 hour'),
			fresh AS (UPDATE chapters c SET pushed = true FROM public_chapters p
				WHERE p.id = c.id AND NOT c.pushed AND c.work_id IN (SELECT work_id FROM ready) RETURNING c.id, c.work_id, c.number, c.published_at),
			replies AS (UPDATE comments SET pushed = true WHERE NOT pushed
				RETURNING id, chapter_id, parent_id, reply_to, user_id, body, spoiler, created_at)
			SELECT d.id::text AS device, w.slug, w.title, w.adult, trim_scale(min(c.number))::text AS number, trim_scale(max(c.number))::text AS last,
				count(*)::int AS chapters, '' AS comment, '' AS nick, '' AS body, false AS spoiler
			FROM fresh c JOIN works w ON w.id = c.work_id
			JOIN library b ON b.work_id = w.id AND NOT b.muted AND c.published_at > greatest(b.added_at, now() - interval '2 days')
			JOIN devices d ON d.user_id = b.user_id AND d.chapters`+signedDevice+`
			WHERE NOT EXISTS (SELECT 1 FROM reads WHERE user_id = b.user_id AND chapter_id = c.id) GROUP BY d.id, w.id
			UNION ALL
			SELECT d.id::text, w.slug, w.title, w.adult, trim_scale(c.number)::text, '', 0, m.id::text, a.nick, m.body, m.spoiler
			FROM replies m JOIN devices d ON d.replies AND d.user_id <> m.user_id
				AND d.user_id IN (m.reply_to, (SELECT user_id FROM comments WHERE id = m.parent_id))`+signedDevice+`
			JOIN users a ON a.id = m.user_id JOIN public_chapters c ON c.id = m.chapter_id JOIN works w ON w.id = c.work_id
			WHERE m.body <> '' AND m.created_at > now() - interval '1 day'`)
		if err != nil {
			return err
		}
		events, err := pgx.CollectRows(rows, pgx.RowToStructByName[PushEvent])
		if err != nil || len(events) == 0 {
			return err
		}
		devices, payloads := make([]string, len(events)), make([]string, len(events))
		for i, e := range events {
			devices[i], payloads[i] = e.Device, compose(e)
		}
		_, err = tx.Exec(ctx, `INSERT INTO pushes (device_id, payload) SELECT * FROM unnest($1::uuid[], $2::text[])`, devices, payloads)
		return err
	})
}

type Push struct {
	ID       int64
	Payload  string
	Device   string
	Endpoint string
	P256dh   []byte
	Auth     []byte
}

// TakePushes reserva envios. Quem não for concluído volta para a fila depois de alguns minutos.
func (s *Store) TakePushes(ctx context.Context, limit int) ([]Push, error) {
	return list[Push](ctx, s, `UPDATE pushes p SET tries = tries + 1, due = now() + (tries + 1) * interval '5 minutes' FROM devices d
		WHERE d.id = p.device_id AND p.id IN (SELECT id FROM pushes WHERE due <= now() AND tries < 5 ORDER BY due LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING p.id, p.payload, d.id::text AS device, d.endpoint, d.p256dh, d.auth`, limit)
}

func (s *Store) DonePush(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM pushes WHERE id = $1`, id)
	return err
}
