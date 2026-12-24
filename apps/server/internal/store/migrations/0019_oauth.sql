CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  redirect_uris TEXT NOT NULL,
  created_at    TEXT NOT NULL
);

CREATE TABLE oauth_codes (
  hash          TEXT PRIMARY KEY,
  client_id     TEXT NOT NULL,
  redirect_uri  TEXT NOT NULL,
  subject       TEXT NOT NULL,
  name          TEXT NOT NULL,
  email         TEXT NOT NULL,
  scope         TEXT NOT NULL,
  resource      TEXT NOT NULL,
  challenge     TEXT NOT NULL,
  expires_at    TEXT NOT NULL
);

CREATE TABLE oauth_tokens (
  hash        TEXT PRIMARY KEY,
  kind        TEXT NOT NULL,
  client_id   TEXT NOT NULL,
  subject     TEXT NOT NULL,
  name        TEXT NOT NULL,
  email       TEXT NOT NULL,
  scope       TEXT NOT NULL,
  resource    TEXT NOT NULL,
  expires_at  TEXT NOT NULL,
  created_at  TEXT NOT NULL
);

CREATE INDEX oauth_tokens_expires_at ON oauth_tokens (expires_at);
CREATE INDEX oauth_codes_expires_at ON oauth_codes (expires_at);
