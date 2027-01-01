CREATE Table if not EXISTS titles (
    id  INTEGER PRIMARY KEY,
    type TEXT   NOT NULL CHECK (type IN ('game', 'film')),
    name TEXT   NOT NULL,
    year INTEGER,
    cover_url TEXT,
    external_id TEXT    NOT NULL,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (type, external_id)
);

CREATE TABLE IF NOT EXISTS reviews (
    id INTEGER PRIMARY KEY,
    title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
    rating INTEGER NOT NULL CHECK (rating BETWEEN 0 AND 10),
    review TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_reviews_title_id ON reviews(title_id);

CREATE TABLE IF NOT EXISTS covers (
    title_id INTEGER PRIMARY KEY REFERENCES titles(id) ON DELETE CASCADE,
    mime TEXT NOT NULL,
    data BLOB NOT NULL,
    version TEXT NOT NULL
);
