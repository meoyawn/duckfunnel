CREATE TABLE IF NOT EXISTS events (
  id UUID NOT NULL,
  "time" TIMESTAMP NOT NULL,
  received TIMESTAMP NOT NULL,
  source VARCHAR NOT NULL,
  "name" VARCHAR NOT NULL,
  -- The person when the event arrived; `merges` says who that person is now.
  person UUID NOT NULL,
  install VARCHAR,
  visitor VARCHAR,
  path VARCHAR,
  channel VARCHAR,
  referrer VARCHAR,
  utm_source VARCHAR,
  utm_medium VARCHAR,
  utm_campaign VARCHAR,
  utm_term VARCHAR,
  utm_content VARCHAR,
  country VARCHAR,
  os VARCHAR,
  browser VARCHAR,
  device VARCHAR,
  app_version VARCHAR,
  amount BIGINT,
  currency VARCHAR,
  properties VARCHAR,
  os_version VARCHAR
);

DROP VIEW IF EXISTS activity;
ALTER TABLE events ADD COLUMN IF NOT EXISTS os_version VARCHAR;

CREATE TABLE IF NOT EXISTS people (
  id UUID PRIMARY KEY,
  account VARCHAR,
  first_seen TIMESTAMP NOT NULL,
  -- The first visit that can be attributed, whatever device it was on.
  touched TIMESTAMP,
  channel VARCHAR,
  referrer VARCHAR,
  utm_source VARCHAR,
  utm_medium VARCHAR,
  utm_campaign VARCHAR,
  utm_term VARCHAR,
  utm_content VARCHAR,
  landing VARCHAR,
  country VARCHAR,
  hidden BOOLEAN NOT NULL DEFAULT false
);

CREATE TABLE IF NOT EXISTS aliases (
  kind VARCHAR NOT NULL,
  "value" VARCHAR NOT NULL,
  person UUID NOT NULL,
  added TIMESTAMP NOT NULL,
  PRIMARY KEY (kind, "value")
);

-- Events from before clients said what device they were on: a computer's system can only be on a computer. Ingest
-- does the same for new ones, so after the first time nothing matches.
UPDATE events SET device = 'desktop'
WHERE device IS NULL AND os IN ('macos', 'windows', 'linux', 'chromeos');

-- A person who turned out to be someone already known.
CREATE TABLE IF NOT EXISTS merges (
  person UUID PRIMARY KEY,
  into_person UUID NOT NULL
);

-- Events by who the person is now, without the team's own.
CREATE OR REPLACE VIEW activity AS
SELECT e.* EXCLUDE (person), coalesce(m.into_person, e.person) AS person
FROM events AS e
LEFT JOIN merges AS m ON m.person = e.person
LEFT JOIN people AS p ON p.id = coalesce(m.into_person, e.person)
WHERE p.hidden IS NOT TRUE;

-- People with how they came: their first visit, only when nothing of theirs was recorded before it. Someone who signed
-- up, paid or used the app before any visit of theirs came some way nobody saw, and a later visit, such as a customer
-- coming back to their account, is not how they came.
CREATE OR REPLACE VIEW origins AS
SELECT * EXCLUDE (came) REPLACE (
  if(came, touched, NULL) AS touched, if(came, channel, NULL) AS channel, if(came, referrer, NULL) AS referrer,
  if(came, utm_source, NULL) AS utm_source, if(came, utm_medium, NULL) AS utm_medium,
  if(came, utm_campaign, NULL) AS utm_campaign, if(came, utm_term, NULL) AS utm_term,
  if(came, utm_content, NULL) AS utm_content, if(came, landing, NULL) AS landing
)
FROM (SELECT *, touched <= first_seen AS came FROM people);
