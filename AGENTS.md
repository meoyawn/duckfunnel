# duckfunnel

- Change the ingest contract in `api/openapi.yaml`, then `moon run :codegen`. Never edit or commit
  `internal/openapi`. The SDKs' wire types (`sdk/go/internal/openapi`, `sdk/browser/src/gen`,
  `sdk/server/src/gen`, `sdk/dart/lib/src/gen`) are generated too, and committed, since programs take the SDKs straight from this repository.
- The SDKs never fail their program: they drop what they can't send, retry 429, 5xx and lost connections
  with the same event IDs, split a batch duckfunnel refuses so one bad event goes alone, and give up when
  their deadline ends. `sdk/go` and `sdk/server` (TypeScript) are for backends (server clients) and do the same;
  `sdk/browser` is for pages and `sdk/dart` for apps (public clients).
- One installation is one project. Ingest must find every known client in memory
  (`internal/server/tenants.go`); whatever changes a client reloads them.
- Every claim about a person comes from a server client. Treat a public client's secret as published.
- Two accounts never become one person (`internal/warehouse/identity.go`).
- Agents' SQL runs in a process of its own on a snapshot (`duckfunnel query`), never on the live file.
- Tests are end to end, in `e2e`, against the real binary. Never write unit tests.
- Dates in tests stay valid forever: a public client's events must be recent, the rest can be fixed.
- Never put `/event` in a path the dashboard requests: ad blockers refuse it on a host named analytics.
- The dashboard is Solid 2 and plain CSS, without a router, a query or a chart library.
- Never commit real data, credentials or names of people.
