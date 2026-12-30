-- Erros em capítulos, avisados pelos leitores. Somem quando a equipe resolve.
CREATE TABLE chapter_issues (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('faltando', 'ordem', 'imagem', 'trocado', 'outro')),
    page       int CHECK (page >= 1), -- vazio: a pessoa não disse
    note       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX chapter_issues_chapter ON chapter_issues (chapter_id, created_at);
CREATE INDEX chapter_issues_user ON chapter_issues (user_id, created_at);
