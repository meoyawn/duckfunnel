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
- **Cross-client funnels** — follows one person across website, apps, and backend with conversion rates and median time between steps, in order or in any order.
- **Revenue attribution** — breaks down channel, source, campaign, referrer, landing page, country, OS, and device down to who paid in the chosen days and how much, by where each payer first came from, expanding into individual referring links. Ranked by revenue, paying people or people; people with no first visit on record, or seen before it (a customer coming back later did not come by that visit), are one Unknown row, so the rows add up to the overview's revenue.
- **Pages viewed before converting** — every page people viewed, not only the first, with how many went on to each step after it. Each payer's money goes to the pages they viewed before they first paid: split evenly, or whole to the last or the first page; payers who viewed none are one row, so every credit adds up to the overview's revenue.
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
- `duckfunnel name` (or **Settings**) names the project after your product: the dashboard, the consent page and agents' MCP connection then call it `<name> Analytics`, such as Fieldnotes Analytics, at once.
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

Or use an SDK, which never fails its program: it drops what it can't send, retries 429, 5xx and lost connections with the same event IDs, and splits a batch duckfunnel refuses so one bad event goes alone.

- **Go**, for a backend with a `server` client: `go get github.com/meoyawn/duckfunnel/sdk/go`. `Client.Send` keeps trying until it knows, for a program with an outbox of its own; a `Queue` sends in the background and never blocks. Events may carry the time they happened, so history imports with its own times.

  ```go
  client := duckfunnel.New(origin, id, secret, duckfunnel.Options{})
  result, err := client.Send(ctx, duckfunnel.Event{ID: "signed_up:" + userID, Name: "signed_up", Account: userID, Install: visitorID})
  err = client.Here(ctx, duckfunnel.Presence{Account: userID, UserAgent: request.UserAgent()}) // once a minute while they are
  err = client.Forget(ctx, duckfunnel.Person{Account: userID})                                 // when they delete their account
  ```

- **TypeScript**, for a Node, Bun or Deno backend with a `server` client: add `github:meoyawn/duckfunnel#vX.Y.Z&path:/sdk/server` (TypeScript source, no dependencies). It does what the Go one does.

  ```ts
  const client = duckfunnel({ origin: "https://huh.example.com", client: { id, secret } })
  const queue = client.queue()
  queue.track({ id: `signed_up:${userID}`, name: "signed_up", account: userID, install: visitorID })
  await client.forget({ account: userID })
  ```

- **Browser**, for pages with a `public` client: add `github:meoyawn/duckfunnel#vX.Y.Z&path:/sdk/browser` (TypeScript source, for bundlers). It sends with `fetch` keepalive or `sendBeacon`, with no preflight, so a page that is closing still sends: a public client's key goes in the URL as `?key=ID:SECRET`, which duckfunnel refuses for a server client. The page keeps its own visitor ID and hands the same one to its server at signup. `forget` deletes a visitor who opted out.

  ```ts
  const counter = duckfunnel({ origin: "https://huh.example.com", client: { id, secret }, install: () => visitorID })
  counter.page()
  counter.daily("app_active")
  ```

- **Dart**, for Flutter apps with a `public` client: a git dependency on this repository with `path: sdk/dart`. What it counts offline waits in a store of the app's, and goes once there is a connection, by the server's clock when the device's is off. `daily` counts someone active once a day, `here` says they have the app open, and `forget` deletes an install that opted out.

  ```dart
  final counter = Duckfunnel(Uri.parse('https://huh.example.com'), id: id, secret: secret, install: () => installID);
  await counter.start();
  counter.daily('app_opened');
  ```

Ingest on a host of its own whose name no blocklist has, such as `huh.example.com`: ad blockers drop requests to `analytics.*`. Or generate a typed client from [api/openapi.yaml](api/openapi.yaml), for example with [oasmith](https://github.com/responsibleapi/oasmith).

- **Server vs. public clients** — a `server` client keeps its secret and may send user identities and revenue; a `public` client ships in an app, sends only allowlisted events per install, and is rate-limited.
- **Identity & privacy** — identify people with `visitor`, `install`, `account`, or `email` (stored only as a keyed hash). Sending two in one event merges them retroactively; two accounts never merge. `POST /v1/forget` deletes a person.
- **Devices** — set `device` (`phone`, `tablet`, `desktop`, `tv`, `other`) when the client knows better than the User-Agent (e.g., iPadOS Safari or native apps); otherwise inferred from User-Agent or `os`.
- **Online presence** — `POST /v1/here` once a minute marks someone online for 2.5 minutes (kept in memory, never stored as an event).

## Funnels

Set what counts under **Settings**, or pipe the JSON to `duckfunnel config --data /var/lib/duckfunnel`. A funnel counts the people who took its first step in the chosen days, and how many of them went on to each later step, however long it took: no step has a deadline. A step is any of its `events`, from any client unless `sources` names some.

```json
{
  "visitEvents": ["page_viewed"],
  "activeEvents": ["note_written"],
  "funnels": [{
    "id": "main", "name": "Visit to paid", "anyOrder": true,
    "steps": [
      {"label": "Visited", "events": ["page_viewed"]},
      {"label": "Signed up", "events": ["signed_up"]},
      {"label": "Wrote a note", "events": ["note_written"], "sources": ["app"]},
      {"label": "Paid", "events": ["paid"]}
    ]
  }]
}
```

- **In order** (the default): a step counts whoever took it after the step before. "Usually takes" is the median time from that step.
- **`"anyOrder": true`** (**Steps in any order** in Settings): a step counts whoever took it and every step before it after the first, in whatever order, such as people who pay before they write anything. "Usually takes" is then from the last of the steps before, among the people who took this one after them; whoever took it earlier took no time to get there, and a step nobody took last shows "–". Attribution and Pages count the same way.

## MCP

Point any MCP client at `https://analytics.example.com/mcp` to authorize via OAuth in the dashboard, or mint a bearer token for local agents with `duckfunnel token --data /var/lib/duckfunnel --name agent`.

Exposes `project`, `overview`, `funnel`, `attribution`, `pages`, `compare`, `active`, `retention`, and read-only DuckDB `query` (executed in an isolated subprocess on a snapshot).

`compare` says whether a change worked: for a start event, how many people reached each goal within a number of days of it, and what they paid, in the days before the change next to the days after. Everyone gets the same time, people who still have some are apart, and it says plainly when there are too few to tell. For an email [pochta](https://github.com/meoyawn/pochta) sends, start from what triggers it, such as `signed_up`.

## Develop

```sh
moon run :check        # lint, type check, and e2e tests against the real binary
moon run :codegen      # regenerate Go wire types from api/openapi.yaml
cd web && aube run dev # dashboard dev server on :5173 (serve with --base http://localhost:5173)
```

## License

[MIT](LICENSE)
