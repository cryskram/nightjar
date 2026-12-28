# Nightjar: rules for every agent

Nightjar is an uptime and incident monitor: one Go binary (`api/`, subcommands `api`, `worker`, `key`, `seed`, `ctl`),
Postgres, and a static vanilla-JS UI served by nginx. It runs on a small VPS, so memory and CPU matter.
Several agents work in THIS SAME CHECKOUT at the same time. Follow these rules exactly.

## Hard rules
1. **Only create or edit the files your task lists as yours.** If a shared file needs a change, say so in your report.
2. **No new dependencies.** Go standard library, `github.com/jackc/pgx/v5` and `go.yaml.in/yaml/v3` only.
   Never run `go get` or `go mod tidy`. UI: plain HTML, CSS and ES modules; no npm, no CDN.
3. **Never run git commands that change state.** The coordinator commits.
4. **Never run docker.**
5. Test your package: `cd api && go vet ./internal/<yours> && go test ./internal/<yours>`. Never `./...`: other
   packages may be half written. Test files (`*_test.go`) stay on this machine and are git-ignored.
   Tests must not use the real network: use `httptest`, local listeners and `internal/coretest`.
6. Keep it small and readable: no speculative options, no interfaces with one implementation. Comment only what the
   code cannot show, in one line.

## Layout
- `api/main.go`: subcommands; calls each package's `Register(*core.App)`.
- `api/internal/core`: read all of it first, it is short.
  - `db.go`: `Q` (pool or transaction), `Tx`, `All[T]`, `One[T]`, `Now`, `Env`, `EnvInt`. `schema.sql` has every table.
  - `models.go`: `Monitor`, `Incident`, `Channel`, their column lists, `Outcome`, `GetMonitor` (404 when missing), `Current`, `Pct`, `IsPublic`.
  - `http.go`: `App.Handle`, `JSON`, `Err`, `Decode`, `Body`, `PathID` (path value `{id}`), `QueryInt/Bool/Time`, `ParseTime`.
  - `app.go`: `App`, `Job`, `OnResult`, `OnIncident`, `EmitIncident`, `RecordResult` (own transaction, then alerts), `Checks`, `Notifiers`, `Suppressors`.
- `api/internal/httpd`: API keys, rate limit, audit, access log. `api/internal/status`: the public status.
- `web/`: the public page at `/`, the owner's pages under `/admin/`.

## API conventions
- Handlers: `a.Handle("GET /api/things/{id}", func(w, r) error)`. Return `core.Err(422, "...")` for client mistakes.
  Every error body is `{"detail": "<one readable sentence>"}`.
- 201 on create, 204 with no body on delete, 404 when missing, 422 for invalid input.
- Empty lists are `[]`, never `null`. Missing values are `null`, not omitted.
- PATCH changes only the fields that are present. Decode into pointer fields.
- Always pass `r.Context()`; stream or aggregate in SQL instead of loading many rows.

## Monitor types
- `http`: target URL. config: `method` (GET), `expected_status` (list of ints, default 200-399), `keyword`, `headers`.
- `tcp`: `host:port`. `ssl`: `host` or `host:port`, config `warn_days` (14).
- `dns`: hostname. config: `record_type` (A), `expected`, `nameserver`.
- `push`: heartbeat. config: `token` (generated), `grace_s` (60). Down when silent for interval_s + grace_s.
- Any type: `public` (true lists it on the public page), `url` (its public link), `analytics_site_tag`.
