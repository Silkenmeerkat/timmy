-- Timmy memory schema. One schema for SQLite and PostgreSQL, so it sticks to
-- portable types: BIGINT unix-nanosecond timestamps, TEXT JSON documents,
-- INTEGER flags and DOUBLE PRECISION scores. Statements are separated by
-- semicolons at the end of a line; do not put semicolons inside literals.

CREATE TABLE scans (
    id         BIGINT PRIMARY KEY,
    started_at BIGINT NOT NULL
);

CREATE TABLE facts (
    scan_id BIGINT NOT NULL REFERENCES scans (id),
    fact_id TEXT   NOT NULL,
    data    TEXT   NOT NULL,
    PRIMARY KEY (scan_id, fact_id)
);

CREATE TABLE findings (
    id           TEXT    PRIMARY KEY,
    check_id     TEXT    NOT NULL,
    resource_id  TEXT    NOT NULL,
    severity     TEXT    NOT NULL,
    status       TEXT    NOT NULL CHECK (status IN ('open', 'fixed', 'dismissed')),
    first_seen   BIGINT  NOT NULL,
    last_seen    BIGINT  NOT NULL,
    times_seen   INTEGER NOT NULL,
    last_scan_id BIGINT  NOT NULL REFERENCES scans (id),
    data         TEXT    NOT NULL
);

CREATE INDEX findings_status ON findings (status);

CREATE TABLE stories (
    scan_id BIGINT  NOT NULL REFERENCES scans (id),
    idx     INTEGER NOT NULL,
    data    TEXT    NOT NULL,
    PRIMARY KEY (scan_id, idx)
);

CREATE TABLE drafts (
    scan_id BIGINT  NOT NULL REFERENCES scans (id),
    idx     INTEGER NOT NULL,
    data    TEXT    NOT NULL,
    PRIMARY KEY (scan_id, idx)
);

CREATE TABLE audit_events (
    id      BIGINT PRIMARY KEY,
    at      BIGINT NOT NULL,
    kind    TEXT   NOT NULL,
    actor   TEXT   NOT NULL,
    payload TEXT   NOT NULL
);

CREATE TABLE llm_cache (
    cache_key  TEXT   PRIMARY KEY,
    value      TEXT   NOT NULL,
    created_at BIGINT NOT NULL
);

CREATE TABLE router_outcomes (
    id         BIGINT           PRIMARY KEY,
    at         BIGINT           NOT NULL,
    job        TEXT             NOT NULL,
    model      TEXT             NOT NULL,
    success    DOUBLE PRECISION NOT NULL,
    cost_usd   DOUBLE PRECISION NOT NULL,
    latency_ms BIGINT           NOT NULL
);

CREATE INDEX router_outcomes_job_at ON router_outcomes (job, at);

CREATE TABLE skill_evals (
    id     BIGINT           PRIMARY KEY,
    at     BIGINT           NOT NULL,
    job    TEXT             NOT NULL,
    model  TEXT             NOT NULL,
    score  DOUBLE PRECISION NOT NULL,
    passed INTEGER          NOT NULL
);

CREATE INDEX skill_evals_job ON skill_evals (job)
