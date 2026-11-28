CREATE TABLE charges (
  id            INTEGER PRIMARY KEY,
  job_id        INTEGER REFERENCES jobs (id) ON DELETE SET NULL,
  collection_id TEXT,
  provider      TEXT NOT NULL,
  item          TEXT NOT NULL DEFAULT '',
  ref           TEXT NOT NULL DEFAULT '',
  at            TEXT NOT NULL,
  day           TEXT NOT NULL,
  cost_usd      REAL NOT NULL
);

CREATE INDEX charges_by_day ON charges (day);
CREATE INDEX charges_by_job ON charges (job_id);
CREATE UNIQUE INDEX charges_by_ref ON charges (provider, ref) WHERE ref != '';

INSERT INTO charges (job_id, collection_id, provider, at, day, cost_usd)
SELECT id, collection_id, 'openrouter', coalesce(finished_at, created_at), date(coalesce(finished_at, created_at), 'localtime'), cost_usd
FROM jobs WHERE cost_usd > 0;
