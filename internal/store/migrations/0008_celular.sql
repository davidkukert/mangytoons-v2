-- Avisos no celular, pelo serviço de push do navegador.
CREATE TABLE push_key (one boolean PRIMARY KEY DEFAULT true CHECK (one), private bytea NOT NULL); -- identifica o site; trocar invalida todos os aparelhos
CREATE TABLE devices (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    endpoint   text NOT NULL UNIQUE,
    p256dh     bytea NOT NULL,
    auth       bytea NOT NULL,
    chapters   boolean NOT NULL,
    replies    boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX devices_user ON devices (user_id);
CREATE TABLE pushes ( -- fila de envio
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    device_id  uuid NOT NULL REFERENCES devices ON DELETE CASCADE,
    payload    text NOT NULL,
    tries      int NOT NULL DEFAULT 0,
    due        timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pushes_due ON pushes (due);
CREATE INDEX pushes_device ON pushes (device_id);
-- pushed: já passou pela fila. O que está no ar hoje não vira aviso; o que entrar daqui em diante, sim.
ALTER TABLE chapters ADD COLUMN pushed boolean NOT NULL DEFAULT true;
ALTER TABLE chapters ALTER COLUMN pushed SET DEFAULT false;
UPDATE chapters SET pushed = false WHERE published_at IS NULL OR published_at > now();
CREATE INDEX chapters_unpushed ON chapters (work_id) WHERE NOT pushed;
ALTER TABLE comments ADD COLUMN pushed boolean NOT NULL DEFAULT true;
ALTER TABLE comments ALTER COLUMN pushed SET DEFAULT false;
CREATE INDEX comments_unpushed ON comments (id) WHERE NOT pushed;
