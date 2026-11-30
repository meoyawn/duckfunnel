CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  -- What an authenticator stores for the user: random, so it says nothing.
  handle BLOB NOT NULL UNIQUE,
  created INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS passkeys (
  id BLOB PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  credential TEXT NOT NULL,
  created INTEGER NOT NULL,
  used INTEGER NOT NULL
) STRICT;

-- What an owner made on the server signs in with.
CREATE TABLE IF NOT EXISTS keys (
  user_id TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  key BLOB NOT NULL UNIQUE,
  created INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS sessions (
  token BLOB PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL
) STRICT;

-- A passkey ceremony between its two requests.
CREATE TABLE IF NOT EXISTS ceremonies (
  token BLOB PRIMARY KEY,
  session TEXT NOT NULL,
  link BLOB,
  user_id TEXT NOT NULL,
  name TEXT NOT NULL,
  expires INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  config TEXT NOT NULL,
  -- Keys the project's email hashes.
  email_key BLOB NOT NULL,
  created INTEGER NOT NULL
) STRICT;

-- A project's logo: an SVG image, and what tells it from the one before.
CREATE TABLE IF NOT EXISTS logos (
  project_id TEXT PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
  svg TEXT NOT NULL,
  version TEXT NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS members (
  project_id TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  role TEXT NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (project_id, user_id)
) STRICT;

-- Single-use links: an invite to a project, or a way back in for a user.
CREATE TABLE IF NOT EXISTS links (
  token BLOB PRIMARY KEY,
  id TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL,
  project_id TEXT REFERENCES projects (id) ON DELETE CASCADE,
  role TEXT,
  user_id TEXT REFERENCES users (id) ON DELETE CASCADE,
  label TEXT NOT NULL,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL,
  used INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS clients (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  secret BLOB NOT NULL,
  -- The events a public client may send.
  events TEXT NOT NULL,
  created INTEGER NOT NULL,
  revoked INTEGER,
  used INTEGER,
  UNIQUE (project_id, name)
) STRICT;

CREATE TABLE IF NOT EXISTS tokens (
  token BLOB PRIMARY KEY,
  id TEXT NOT NULL UNIQUE,
  user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  -- Only a token an MCP client got through OAuth has these.
  oauth_client TEXT,
  refresh BLOB UNIQUE,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL,
  used INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS oauth_clients (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  redirects TEXT NOT NULL,
  created INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS oauth_codes (
  code BLOB PRIMARY KEY,
  client_id TEXT NOT NULL,
  client_name TEXT NOT NULL,
  user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  redirect TEXT NOT NULL,
  challenge TEXT NOT NULL,
  expires INTEGER NOT NULL
) STRICT;
