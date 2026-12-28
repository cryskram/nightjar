Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/stats/, api/internal/badges/, api/internal/export/ and api/internal/retention/.
Port beacon/features/stats.py, badges.py, export.py, and retention.py together with dailyuptime.py (both in package retention).
- stats and history must aggregate in SQL (count/avg/percentile_disc, bucket index computed in SQL). They must not load raw rows into Go.
  percentile_disc matches the nearest-rank method used in Python. A bucket with no checks still appears.
- export must stream: iterate the rows and write CSV with encoding/csv, or JSON element by element; never hold all rows in memory.
  CSV booleans stay True/False as in Python and empty values are empty. CSV cells that start with = + - @ in text columns (name, error, cause)
  get a leading apostrophe, because spreadsheets run them as formulas.
- badges: escape label and value for XML; keep the SVG identical.
- retention: export Rollup(ctx, q core.Q, now time.Time) error and Prune(ctx, q, now) (checks, incidents int64, err error). Prune MUST call Rollup first.
  Rollup semantics: refresh today and yesterday, fill older days that have no totals, and never lower an existing day's check count
  (INSERT ... ON CONFLICT ... DO UPDATE ... WHERE excluded.checks >= daily_uptime.checks). Days are UTC. One SQL statement can do it.
  Jobs: rollup every 5 min, prune every hour. RETENTION_DAYS (30) and INCIDENT_RETENTION_DAYS (365) are read at call time; a value below 1 must never
  delete everything: treat it as the default.

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
