-- Capítulo traduzido com ajuda de IA.
ALTER TABLE chapters ADD COLUMN ai boolean NOT NULL DEFAULT false;

CREATE OR REPLACE VIEW public_chapters AS
SELECT c.id, c.work_id, c.group_id, c.number, c.title, c.published_at, p.pages, c.ai
FROM chapters c
JOIN works w ON w.id = c.work_id AND w.published
JOIN LATERAL (SELECT count(*)::int AS pages FROM pages WHERE chapter_id = c.id) p ON p.pages > 0
WHERE c.published_at <= now();
