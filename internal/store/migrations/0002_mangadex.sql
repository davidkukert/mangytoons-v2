-- Obra de onde vieram os dados, no MangaDex; vazio para as cadastradas à mão.
ALTER TABLE works ADD COLUMN mangadex text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX works_mangadex ON works (mangadex) WHERE mangadex <> '';
