# duckfunnel

Single-binary product analytics server.

One Go binary, [DuckDB](https://duckdb.org) for events, SQLite for settings and team, zero external services. Tracks one person across your website, apps, and backend — from first visit to payment — with an embedded dashboard, HTTP API, live presence, and OAuth [MCP](https://modelcontextprotocol.io) server.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/dashboard-dark.png">
  <img alt="duckfunnel overview showing live online users, visitors, active users, revenue, daily traffic by device, and a visit-to-paid funnel" src="docs/dashboard.png">
</picture>

## vs. self-hosted PostHog

| | [Self-hosted PostHog](https://posthog.com/docs/self-host) (minimum) | **duckfunnel** |
| --- | --- | --- |
| **CPU** | 4 vCPUs | 1 shared vCPU (`0%` idle) |
| **RAM** | 16 GB | ~60–170 MB RSS (384 MB DuckDB cap) |
| **Disk** | 30+ GB | 90 MB binary + DuckDB & SQLite files |
| **Stack** | Docker Compose (ClickHouse, Kafka, Postgres, Redis, …) | 1 binary |

## Features

- **Single binary, embedded storage** — DuckDB for analytics events, SQLite for project settings, clients, and team, with nightly and `SIGUSR1` backups.
- **Cross-client funnels** — follows one person across website, apps, and backend with conversion rates and median time between steps.
- **Revenue attribution** — breaks down channel, source, campaign, referrer, landing page, country, OS, and device down to money paid, expanding into individual referring links.
- **Active users & retention** — deduplicated DAU/WAU/MAU across surfaces, operating systems, and devices, plus weekly retention cohorts.
- **Live presence** — in-memory `online now` count and per-surface/device breakdown without polluting the event stream.
- **No SDK required** — one OpenAPI 3.2 contract ([api/openapi.yaml](api/openapi.yaml), also served at `/openapi.yaml`), with bot and app-store reviewer filtering built in.
- **Simple auth** — one owner key for initial sign-in, invite links and passkeys for the team, one installation per project with custom name and SVG logo.
- **AI-ready MCP server** — OAuth-protected `/mcp` endpoint with ready-made report tools and read-only DuckDB SQL on isolated snapshots.

## Quick start

Download a binary from [Releases](https://github.com/meoyawn/duckfunnel/releases) (Linux `amd64`/`arm64`, glibc 2.39+), or build from source with [mise](https://mise.jdx.dev) and `moon run :build` (writes `.cache/duckfunnel`).

```sh
duckfunnel serve --data /var/lib/duckfunnel --base https://analytics.example.com --trust-proxy
duckfunnel name  --data /var/lib/duckfunnel --name Fieldnotes
duckfunnel owner --data /var/lib/duckfunnel
```

- Listens on `127.0.0.1:8790` (`--listen` to override); put a TLS reverse proxy in front.
- `duckfunnel owner` prints the dashboard sign-in key; re-running rotates it and revokes existing sessions, passkeys, tokens, and unused invites.
- `--trust-proxy` reads caller IPs from `X-Forwarded-For` for rate limits and reviewer filtering.
- Every admin command (`name`, `owner`, `invite`, `sign-in`, `client`, `token`, `config`) works while `serve` is running.
- Nightly and on `SIGUSR1`, writes `control.backup.sqlite` and `backups/events.duckdb` — copy those files, not the live databases.

## Send events

Create a client under **Settings** or with `duckfunnel client --data /var/lib/duckfunnel --name web --kind server`. Send its ID and secret as HTTP Basic credentials:

```sh
curl https://analytics.example.com/v1/in --user "$CLIENT_ID:$CLIENT_SECRET" --json '{
  "events": [{
    "id": "evt_1",
    "name": "page_viewed",
    "visitor": "v_1",
    "url": "https://fieldnotes.example/?utm_source=newsletter"
  }]
}'
```

Generate a typed client from [api/openapi.yaml](api/openapi.yaml) (for example with [oasmith](https://github.com/responsibleapi/oasmith)):

```sh
oasmith --openapi api/openapi.yaml --mode client --lang typescript --out src/gen/analytics
```

- **Server vs. public clients** — a `server` client keeps its secret and may send user identities and revenue; a `public` client ships in an app, sends only allowlisted events per install, and is rate-limited.
- **Identity & privacy** — identify people with `visitor`, `install`, `account`, or `email` (stored only as a keyed hash). Sending two in one event merges them retroactively; two accounts never merge. `POST /v1/forget` deletes a person.
- **Devices** — set `device` (`phone`, `tablet`, `desktop`, `tv`, `other`) when the client knows better than the User-Agent (e.g., iPadOS Safari or native apps); otherwise inferred from User-Agent or `os`.
- **Online presence** — `POST /v1/here` once a minute marks someone online for 2.5 minutes (kept in memory, never stored as an event).

## MCP

Point any MCP client at `https://analytics.example.com/mcp` to authorize via OAuth in the dashboard, or mint a bearer token for local agents with `duckfunnel token --data /var/lib/duckfunnel --name agent`.

Exposes `project`, `overview`, `funnel`, `attribution`, `active`, `retention`, and read-only DuckDB `query` (executed in an isolated subprocess on a snapshot).

## Develop

```sh
moon run :check        # lint, type check, and e2e tests against the real binary
moon run :codegen      # regenerate Go wire types from api/openapi.yaml
cd web && aube run dev # dashboard dev server on :5173 (serve with --base http://localhost:5173)
```

## License

[MIT](LICENSE)
