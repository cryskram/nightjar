Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/configio/ and api/internal/ctl/.
Port beacon/features/configio.py into package configio, and scripts/beaconctl.py plus scripts/seed.py into package ctl.
- configio: GET /api/config/export, POST /api/config/import?dry_run=&prune=. Use these packages by other agents (they exist or will soon; read their source, and if one is still missing wait
  a minute and look again): internal/monitors (Validate, FinalizePush, Insert) and internal/notify (ValidateChannel, InsertChannel).
  Run the whole import in one core.Tx, so a failure changes nothing. Validate every monitor and channel fully before writing (Python was looser; stricter is wanted), including duplicate names in the file.
  Exported field order must stay as in Python. "unchanged" compares values by meaning: 10 equals 10.0, and maps ignore key order. YAML maps must become map[string]any all the way down
  or the JSON column cannot store them. A document whose root is not a mapping, or whose monitors/channels is not a list, is a 422.
- ctl: export Main(args []string, stdout, stderr io.Writer) int with the same subcommands, flags, tables and exit codes as beaconctl (flags may come before or after positional arguments:
  handle both), and Seed(args []string, stdout, stderr io.Writer) int. Program name in messages is "nightjar ctl". Environment: NIGHTJAR_URL (http://localhost:8000), NIGHTJAR_API_KEY.
  Never print the key. The seed's first monitor is named "Nightjar API".

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
