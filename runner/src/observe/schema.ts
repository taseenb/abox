import { RUN_REPOS_SCHEMA } from "./run-repos.js";
import { SIDE_SPEND_SCHEMA } from "./side-spend.js";

/** The derived index's tables (`index.sqlite`, observe/index.ts): another `INDEX_VERSION` is rebuilt from the ledger and trails. */
export const SCHEMA = `
CREATE TABLE files (path TEXT PRIMARY KEY, run_id TEXT, size INTEGER NOT NULL, off INTEGER NOT NULL, mtime_ms INTEGER NOT NULL, ino INTEGER NOT NULL);
CREATE TABLE events (run_id TEXT NOT NULL, off INTEGER NOT NULL, ts TEXT NOT NULL, json TEXT NOT NULL, PRIMARY KEY (run_id, off));
CREATE TABLE runs (
  run_id TEXT PRIMARY KEY, started TEXT NOT NULL, day TEXT NOT NULL, source TEXT NOT NULL, thread TEXT NOT NULL, repo TEXT NOT NULL, kind TEXT NOT NULL,
  outcome TEXT NOT NULL, first_s INTEGER NOT NULL, dur_s INTEGER NOT NULL, cost_usd REAL, block_class TEXT,
  retried INTEGER NOT NULL DEFAULT 0, tokens_in INTEGER, tokens_out INTEGER, diff_files INTEGER, diff_added INTEGER, diff_removed INTEGER,
  diff_stored INTEGER, search TEXT NOT NULL, json TEXT NOT NULL
);
CREATE INDEX runs_started ON runs (started);
CREATE INDEX runs_day ON runs (day);
CREATE INDEX runs_thread ON runs (source, thread);
${RUN_REPOS_SCHEMA}
CREATE TABLE run_sessions (
  run_id TEXT NOT NULL, session TEXT NOT NULL, agent TEXT, parent TEXT, model TEXT, provider TEXT, variant TEXT, started_at TEXT, ended_at TEXT,
  cost_usd REAL NOT NULL, tokens_in INTEGER NOT NULL, tokens_out INTEGER NOT NULL, tokens_reasoning INTEGER NOT NULL, tokens_cache_read INTEGER NOT NULL,
  tokens_cache_write INTEGER NOT NULL, unpriced INTEGER NOT NULL
);
CREATE INDEX run_sessions_run ON run_sessions (run_id);
CREATE TABLE run_steps (run_id TEXT NOT NULL, step TEXT NOT NULL, started TEXT, ended TEXT, ms INTEGER, outcome TEXT);
CREATE INDEX run_steps_run ON run_steps (run_id);
${SIDE_SPEND_SCHEMA}
CREATE TABLE trail (id INTEGER PRIMARY KEY, run_id TEXT NOT NULL, n INTEGER NOT NULL, ts TEXT NOT NULL, session TEXT NOT NULL, kind TEXT NOT NULL, name TEXT, off INTEGER NOT NULL, len INTEGER NOT NULL, text TEXT NOT NULL);
CREATE INDEX trail_run ON trail (run_id, n);
CREATE INDEX trail_ts ON trail (ts, id);
CREATE VIRTUAL TABLE trail_fts USING fts5 (text, content='trail', content_rowid='id', tokenize='unicode61');
`;
