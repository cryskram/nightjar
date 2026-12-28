Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/metrics/ and api/internal/traffic/.
Port beacon/features/metrics.py and traffic.py, one package each.
- metrics: every beacon_ prefix becomes nightjar_. Export Count(method string, status int, d time.Duration), called by the coordinator's middleware; it must be
  safe for concurrent use. Only standard HTTP methods get their own label, anything else counts as "OTHER" (a client could otherwise create endless series).
  Get the latest successful latency per monitor with a LATERAL join, not a window over the whole table. Sort the output so it is stable.
- traffic: export SiteTag(m *core.Monitor) string ("" when absent or not 32 lower-case hex digits). Make the API URL an unexported variable for tests.
  Build the GraphQL request with GraphQL variables rather than string joining if the field types are certain; otherwise JSON-quote values as Python does.
  Sync job every hour, 10 s client timeout, stop at the first failing monitor, and never log the token or a response body. Each monitor's rows are upserted.
  Keep the "missing day is zero after counting began" rule exactly.

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
