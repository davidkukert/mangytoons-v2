CREATE TABLE users (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject    text NOT NULL UNIQUE, -- "sub" do Tifaages
    name       text NOT NULL DEFAULT '',
    email      text NOT NULL DEFAULT '',
    nick       text NOT NULL DEFAULT '', -- apelido público; vazio até a pessoa escolher
    muted      boolean NOT NULL DEFAULT false, -- não comenta nem publica listas
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_nick ON users (lower(nick)) WHERE nick <> '';
CREATE INDEX users_email ON users (lower(email));

CREATE TABLE sessions (
    token_hash  bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    id_token    bytea NOT NULL, -- cifrado
    refresh     bytea NOT NULL, -- cifrado
    permissions text[] NOT NULL DEFAULT '{}',
    checked_at  timestamptz NOT NULL DEFAULT now(), -- última leitura das permissões no Tifaages
    expires_at  timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expires ON sessions (expires_at);

CREATE TABLE works (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    title       text NOT NULL CHECK (title <> ''),
    alt_titles  text[] NOT NULL DEFAULT '{}',
    synopsis    text NOT NULL DEFAULT '',
    author      text NOT NULL DEFAULT '',
    artist      text NOT NULL DEFAULT '',
    kind        text NOT NULL CHECK (kind IN ('manga', 'manhwa', 'manhua', 'webtoon', 'outro')),
    status      text NOT NULL CHECK (status IN ('andamento', 'completa', 'hiato', 'cancelada')),
    direction   text NOT NULL CHECK (direction IN ('vertical', 'rtl', 'ltr')),
    adult       boolean NOT NULL DEFAULT false,
    published   boolean NOT NULL DEFAULT false,
    cover       text NOT NULL DEFAULT '', -- chave base no armazenamento
    search_text text NOT NULL DEFAULT '', -- títulos e autores, sem acentos
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE genres (
    slug text PRIMARY KEY,
    name text NOT NULL
);

CREATE TABLE work_genres (
    work_id uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    genre   text NOT NULL REFERENCES genres ON DELETE CASCADE,
    PRIMARY KEY (work_id, genre)
);
CREATE INDEX work_genres_genre ON work_genres (genre);

CREATE TABLE groups (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    name        text NOT NULL CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    link        text NOT NULL DEFAULT '',
    active      boolean NOT NULL DEFAULT true, -- inativo: a página some e a equipe perde o acesso
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE group_members (
    group_id uuid NOT NULL REFERENCES groups ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);

-- Obras em que o grupo pode publicar.
CREATE TABLE group_works (
    group_id uuid NOT NULL REFERENCES groups ON DELETE CASCADE,
    work_id  uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    PRIMARY KEY (group_id, work_id)
);
CREATE INDEX group_works_work ON group_works (work_id);

CREATE TABLE chapters (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    work_id      uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    group_id     uuid REFERENCES groups ON DELETE SET NULL, -- quem traduziu
    number       numeric(7, 2) NOT NULL CHECK (number >= 0),
    title        text NOT NULL DEFAULT '',
    published_at timestamptz, -- vazio: rascunho; no futuro: agendado
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (work_id, number)
);
CREATE INDEX chapters_published ON chapters (published_at DESC) WHERE published_at IS NOT NULL;

CREATE TABLE pages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    position   int NOT NULL,
    key        text NOT NULL UNIQUE,
    width      int NOT NULL,
    height     int NOT NULL,
    UNIQUE (chapter_id, position) DEFERRABLE INITIALLY DEFERRED
);

-- Capítulo que o leitor pode abrir, com o total de páginas.
CREATE VIEW public_chapters AS
SELECT c.id, c.work_id, c.group_id, c.number, c.title, c.published_at, p.pages
FROM chapters c
JOIN works w ON w.id = c.work_id AND w.published
JOIN LATERAL (SELECT count(*)::int AS pages FROM pages WHERE chapter_id = c.id) p ON p.pages > 0
WHERE c.published_at <= now();

CREATE TABLE library (
    user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    work_id  uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, work_id)
);

CREATE TABLE progress (
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    work_id    uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    page       int NOT NULL CHECK (page >= 1),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, work_id)
);

CREATE TABLE reads (
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    read_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, chapter_id)
);

CREATE TABLE comments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    parent_id  uuid REFERENCES comments ON DELETE CASCADE, -- só um nível de respostas
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    body       text NOT NULL, -- vazio: apagado, mas com respostas
    spoiler    boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX comments_chapter ON comments (chapter_id, created_at);
CREATE INDEX comments_parent ON comments (parent_id);
CREATE INDEX comments_user ON comments (user_id, created_at);

CREATE TABLE lists (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    title       text NOT NULL CHECK (title <> ''),
    description text NOT NULL DEFAULT '',
    public      boolean NOT NULL DEFAULT false,
    hidden      boolean NOT NULL DEFAULT false, -- tirada do ar pela moderação
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX lists_user ON lists (user_id);
CREATE INDEX lists_public ON lists (updated_at DESC) WHERE public AND NOT hidden;

CREATE TABLE list_works (
    list_id  uuid NOT NULL REFERENCES lists ON DELETE CASCADE,
    work_id  uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (list_id, work_id)
);
CREATE INDEX list_works_work ON list_works (work_id);

CREATE TABLE reports (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    comment_id uuid REFERENCES comments ON DELETE CASCADE,
    list_id    uuid REFERENCES lists ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(comment_id, list_id) = 1),
    UNIQUE (user_id, comment_id),
    UNIQUE (user_id, list_id)
);
CREATE INDEX reports_comment ON reports (comment_id);
CREATE INDEX reports_list ON reports (list_id);

-- Arquivos sem uso, à espera de sair do armazenamento.
CREATE TABLE trash (
    key        text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE FUNCTION trash_page() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO trash (key) VALUES (OLD.key) ON CONFLICT DO NOTHING;
    RETURN NULL;
END $$;
CREATE TRIGGER pages_trash AFTER DELETE ON pages FOR EACH ROW EXECUTE FUNCTION trash_page();
