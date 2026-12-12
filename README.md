# duckfunnel

Product analytics in one binary: who came, from where, who signed up, who paid, who came back.

It follows one person through a website, an app and a backend, so a funnel can start with a first
visit and end with a payment, and a campaign is measured in money. Events are kept in
[DuckDB](https://duckdb.org), one file per project; projects, people's access and settings in SQLite.
The same binary takes events, serves the
dashboard and answers AI agents over [MCP](https://modelcontextprotocol.io).

- **Funnels** across clients, with how long each step takes
- **Phone, tablet or desktop**: visitors and active people by device, per day too
- **Attribution** by channel, source, campaign, referrer, first page, country, the app's operating
  system and the first device, down to revenue; each opens into the links people came by: the site a
  link was on, and its labels
- **DAU, WAU and MAU**, each person counted once wherever they are active, and per surface, operating
  system and device
- **Online now**: who has the website or the app in front of them, and on which device and system
- **Retention** by week
- **Several projects**, each with its own name, logo (SVG), database, clients and team
- **An owner key** your password manager fills; **invite links and passkeys** for a team, and not a
  passkey prompt in sight until someone has one
- **MCP** with OAuth: ready-made reports, and read-only SQL on a copy of the events

## Run

Download a binary from [releases](https://github.com/meoyawn/duckfunnel/releases) (Linux, amd64 and
arm64; glibc 2.39 or newer), or build it: [mise](https://mise.jdx.dev) pins every tool, and
`moon run :build` writes `.cache/duckfunnel`.

```sh
duckfunnel serve --data /var/lib/duckfunnel --base https://analytics.example.com --trust-proxy
duckfunnel project --data /var/lib/duckfunnel --slug shop --name Shop
duckfunnel owner --data /var/lib/duckfunnel --project shop
```

It listens on `127.0.0.1:8790`; put a proxy with TLS in front of it. `owner` prints the owner key:
sign in with it, and the rest is in the dashboard. Run again, it replaces the key, and ends the
sessions, passkeys, tokens and unused invites the old one could have made. `--trust-proxy` reads
callers' addresses, which only rate limits use, from `X-Forwarded-For`. Every command but `serve`
works while the server runs.

Every night, and on `SIGUSR1`, it copies each database next to itself: `control.backup.sqlite` and
`projects/<id>/backups/events.duckdb`. Copy those elsewhere, not the live files.

## Send events

Make a client for each part of the product, under Settings or with `duckfunnel client`. It gets an ID,
`<project>.<name>`, and a secret, and sends them as HTTP Basic credentials:

```sh
curl https://analytics.example.com/v1/events --user "$CLIENT_ID:$CLIENT_SECRET" --json '{
  "events": [{"id": "1", "name": "page_viewed", "visitor": "v1", "url": "https://shop.example/?utm_source=news"}]
}'
```

There is no SDK. [api/openapi.yaml](api/openapi.yaml), which a server also has at `/openapi.yaml`,
describes all of it; generate a client from it, for example with
[oasmith](https://github.com/responsibleapi/oasmith):

```sh
oasmith --openapi openapi.yaml --mode client --lang typescript --out src/gen/analytics
```

A **server** client keeps its secret, and may say who someone is and what they paid. A **public**
client ships in an app, where anyone can read its secret: it sends only the events it is allowed to,
for an install, at a limited rate.

### What device

An event's `device` is `phone`, `tablet`, `desktop`, `tv` or `other`. Send it where the client knows
better than its user agent: Safari on an iPad says it is a Mac, Chrome on a big Android tablet that it
is Linux, and an app sends no user agent at all. Left out, the user agent says, or else the system:
macOS, Windows, Linux and ChromeOS are desktops. A tablet whose user agent says Mac is an iPad, on iOS.

### Who is who

An event says who did it with a `visitor` (a browser's cookie ID), an `install` (an app's ID), an
`account` (the product's user ID) or an `email`. An event with two of them joins them into one
person, past events included; two accounts are never joined. Only a keyed hash of an email is kept.
`POST /v1/forget` deletes someone.

### Who is online

`POST /v1/online`, once a minute while someone has the product in front of them, makes them online
until two and a half minutes after the last one. It is kept in memory and is not an event.

## Develop

```sh
moon run :check   # lint, type check, end-to-end tests against the real binary
moon run :codegen # wire types from api/openapi.yaml, into the Git-ignored internal/openapi
cd web && aube run dev # the dashboard on :5173; serve with --base http://localhost:5173
```

## License

[MIT](LICENSE)
