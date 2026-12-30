-- Leituras por capítulo e dia, de quem entrou e de visitantes. São só totais: nada identifica quem leu.
CREATE TABLE chapter_reads (
    chapter_id uuid NOT NULL REFERENCES chapters ON DELETE CASCADE,
    day        date NOT NULL, -- no horário de Brasília
    reads      int NOT NULL DEFAULT 0,
    finishes   int NOT NULL DEFAULT 0, -- chegaram à última página
    PRIMARY KEY (chapter_id, day)
);
