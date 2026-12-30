-- Avisos de capítulo novo e de resposta. São calculados na hora, a partir da biblioteca e dos comentários.
ALTER TABLE users ADD COLUMN notices_seen_at timestamptz NOT NULL DEFAULT now(); -- última visita à página de avisos
ALTER TABLE library ADD COLUMN muted boolean NOT NULL DEFAULT false; -- segue a obra sem receber avisos
ALTER TABLE comments ADD COLUMN reply_to uuid REFERENCES users ON DELETE SET NULL; -- a quem a resposta foi dirigida
CREATE INDEX comments_reply_to ON comments (reply_to) WHERE reply_to IS NOT NULL;
