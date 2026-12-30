-- Notas de 1 a 5 que os leitores dão às obras.
CREATE TABLE ratings (
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    work_id    uuid NOT NULL REFERENCES works ON DELETE CASCADE,
    stars      smallint NOT NULL CHECK (stars BETWEEN 1 AND 5),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, work_id)
);
CREATE INDEX ratings_work ON ratings (work_id);
