-- One row per night the service accepted. A session_id that is started again after it was
-- evicted is a new night with its own id.
CREATE TABLE IF NOT EXISTS nights (
    id         TEXT PRIMARY KEY,
    session_id TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS nights_session_idx ON nights (session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS nights_updated_idx ON nights (updated_at);

-- Every processed event in seq order, with the exact answer it got. payload and response are TEXT,
-- not JSON, because a duplicate must be compared with and answered by the same bytes.
CREATE TABLE IF NOT EXISTS events (
    night_id       TEXT        NOT NULL REFERENCES nights (id) ON DELETE CASCADE,
    seq            BIGINT      NOT NULL,
    type           TEXT        NOT NULL,
    payload        TEXT        NOT NULL,
    status         INTEGER     NOT NULL,
    response       TEXT        NOT NULL,
    compiled_rules JSON,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (night_id, seq)
);
