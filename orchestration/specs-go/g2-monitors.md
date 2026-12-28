Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/monitors/, api/internal/tags/ and api/internal/incidents/.
Port beacon/features/monitors.py, tags.py and incidents.py, one package each.
- monitors must export: ValidateTarget(typ, target string) (string, error); FinalizePush(typ string, config map[string]any) map[string]any
  (copies the map, adds token and grace_s for push); Validate(m *core.Monitor) error (name 1-200 characters, type, target, interval_s >= 10,
  0 < timeout_s <= 60); and Insert(ctx, q core.Q, m *core.Monitor) error (sets ID, Status "unknown", CreatedAt). The config import package will use them.
  Do the PATCH as: load, apply present fields, Validate, FinalizePush, UPDATE only the editable columns (never status or last_checked_at).
  A PATCH that changes the type must validate the existing target against the new type (Python missed this).
- incidents: opening and resolving happens in a.OnResult; after inserting or resolving, call a.EmitIncident(ctx, q, core.IncidentOpened/IncidentResolved, m, &inc).
  Cause is the outcome's error or "check failed". GET /api/incidents limit: default 50, allow 1 to 1000.

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
