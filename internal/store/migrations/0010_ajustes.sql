-- Total de páginas pronto em cada capítulo: contar todas a cada visita deixava as listas de obras lentas.
LOCK TABLE chapters, pages IN ACCESS EXCLUSIVE MODE;
ALTER TABLE chapters ADD COLUMN page_count int NOT NULL DEFAULT 0;
UPDATE chapters c SET page_count = p.n FROM (SELECT chapter_id, count(*) AS n FROM pages GROUP BY chapter_id) p WHERE p.chapter_id = c.id;

CREATE FUNCTION count_page() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        UPDATE chapters SET page_count = page_count + 1 WHERE id = NEW.chapter_id;
    ELSE
        UPDATE chapters SET page_count = page_count - 1 WHERE id = OLD.chapter_id;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER pages_count AFTER INSERT OR DELETE ON pages FOR EACH ROW EXECUTE FUNCTION count_page();

CREATE OR REPLACE VIEW public_chapters AS
SELECT c.id, c.work_id, c.group_id, c.number, c.title, c.published_at, c.page_count AS pages, c.ai
FROM chapters c
JOIN works w ON w.id = c.work_id AND w.published
WHERE c.page_count > 0 AND c.published_at <= now();

CREATE INDEX reads_chapter ON reads (chapter_id);

-- Suspensões de quem apagou os dados: só o resumo do login, para valerem se a pessoa voltar.
CREATE TABLE suspensions (
    subject_hash bytea PRIMARY KEY,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- Quem já contou como leitura em cada dia. A limpeza apaga os dias que passaram.
CREATE TABLE read_marks (
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    day        date NOT NULL,
    finish     boolean NOT NULL,
    PRIMARY KEY (user_id, chapter_id, day, finish)
);
CREATE INDEX read_marks_day ON read_marks (day);

ALTER TABLE sessions ADD COLUMN renewing_until timestamptz; -- uma requisição está falando com o Tifaages por esta sessão
