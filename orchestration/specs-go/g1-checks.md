Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/checks/ and api/internal/push/.
Port beacon/checks/*.py into package checks: Register sets a.Checks["http"|"tcp"|"dns"|"ssl"]. Port beacon/features/push.py into package push.
- Honour m.Timeout() for the whole check, through the context. Outcome.LatencyMS is set on failures too, as in Python.
- http: one shared http.Client/Transport with keep-alives DISABLED so each check tests a fresh connection; follow redirects; read at
  most 2 MiB of the body, and only when a keyword is set; always close the body. User-Agent "Nightjar/1.0". expected_status arrives from JSON as []any of float64.
- dns: use net.Resolver only (A, AAAA, CNAME, MX, TXT, NS); custom nameserver through Resolver.Dial (port 53 unless given). Compare names without case or
  trailing dot. MX answers read "10 mail.example.com." as in dnspython. Keep the error meanings NXDOMAIN, no answer, timeout, expected X not in [...].
- ssl: verify the chain and host name like Python; make the root pool replaceable in tests by an unexported variable.
- push: GET and POST /api/push/{token}; the token lookup must be done in SQL (config->>'token'), enabled push monitors only; the sweep is a 15 s job.
  Record results through a.RecordResult inside core.Tx.

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
