# duckfunnel

- Change the ingest contract in `api/openapi.yaml`, then `moon run :codegen`. Never edit or commit
  `internal/openapi`, and never write an SDK: consumers generate their own from the same file.
- A client's ID is `<project id>.<name>`. Ingest must find everything it needs for a known client in
  memory (`internal/server/tenants.go`); whatever changes a client reloads its tenant.
- Every claim about a person comes from a server client. Treat a public client's secret as published.
- Two accounts never become one person (`internal/warehouse/identity.go`).
- Agents' SQL runs in a process of its own on a snapshot (`duckfunnel query`), never on the live file.
- Tests are end to end, in `e2e`, against the real binary. Never write unit tests.
- Dates in tests stay valid forever: a public client's events must be recent, the rest can be fixed.
- Never put `/event` in a path the dashboard requests: ad blockers refuse it on a host named analytics.
- The dashboard is Solid 2 and plain CSS, without a router, a query or a chart library.
- Never commit real data, credentials or names of people.
