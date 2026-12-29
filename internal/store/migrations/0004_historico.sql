-- reads vira o histórico: uma linha por capítulo aberto, com a última página vista.
ALTER TABLE reads
    ADD COLUMN page int NOT NULL DEFAULT 1 CHECK (page >= 1),
    ADD COLUMN done boolean NOT NULL DEFAULT true; -- chegou ao fim alguma vez
CREATE INDEX reads_recent ON reads (user_id, read_at DESC);

UPDATE reads r SET page = p.pages FROM (SELECT chapter_id, count(*) AS pages FROM pages GROUP BY chapter_id) p WHERE p.chapter_id = r.chapter_id;

-- progress só guardava o último capítulo de cada obra, e reads já responde isso. A tabela fica sem uso,
-- porque a versão anterior ainda grava nela durante o deploy. Uma próxima migração pode apagá-la.
INSERT INTO reads (user_id, chapter_id, page, done, read_at)
SELECT user_id, chapter_id, page, false, updated_at FROM progress
ON CONFLICT (user_id, chapter_id) DO UPDATE SET page = excluded.page, read_at = excluded.read_at;
