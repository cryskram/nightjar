Project: /home/vageesh/Projects/beacon, being renamed to **Nightjar** and ported from Python to Go. Use only the name Nightjar in what you write.
Your shell starts in the home folder: run `cd /home/vageesh/Projects/beacon` first and stay in that folder.
FIRST read AGENTS.md and everything in api/internal/core and api/internal/coretest. Obey the hard rules in AGENTS.md.

The Python original is in /tmp/claude-1000/s/539514311815/scratchpad/ref/api (read-only). Port the behaviour of the files named below faithfully: same routes, JSON fields,
status codes, defaults, ordering, limits and error meanings. Read only the files you need.
A running copy of the original answers at http://127.0.0.1:18101 (no key needed): use curl to see exact responses.
Validation errors differ on purpose: always `{"detail": "<sentence>"}` instead of FastAPI's list.

You own ONLY: api/internal/notify/ and api/internal/maintenance/.
Port beacon/notify/*.py and beacon/features/notifications.py into package notify (webhook.go, slack.go, email.go, channels.go), and
beacon/features/maintenance.py into package maintenance.
- notify.Register fills a.Notifiers, mounts the /api/channels routes and subscribes with a.OnIncident. Export ValidateChannel(typ string, config map[string]any) error
  and InsertChannel(ctx, q core.Q, c *core.Channel) error; the config import package will use them.
- Before sending, ask every a.Suppressors entry; one that fails is logged and ignored. A failed delivery is stored in notification_log and never returned as an error.
- Time limits: webhook 5 s, slack 5 s, email 10 s for the whole conversation, using the context and a connection deadline.
- webhook signature header is X-Nightjar-Signature: sha256=<hex HMAC of the exact body bytes>.
- email: net/smtp over a connection you dial with a timeout; SMTP_HOST, SMTP_PORT (1025), SMTP_FROM (nightjar@localhost), SMTP_USER, SMTP_PASSWORD; STARTTLS then login only
  when SMTP_USER is set. multipart/alternative with text and HTML, UTF-8, encoded subject. Strip CR and LF from every header value: monitor names
  reach the subject, and header injection must be impossible. Test that.
- maintenance.Register mounts the routes and appends a suppressor. Export In(ctx, q core.Q, monitorID int, at time.Time) (bool, error). Accept times through core.ParseTime.

Every package exposes `func Register(a *core.App)` and main.go (coordinator's file) calls it. Do not create main.go.
Write tests for the normal path, each validation failure, 404s, empty lists as [] and the edge cases you find in the Python tests
(/tmp/claude-1000/s/539514311815/scratchpad/ref/api/tests). Use coretest.New(t, Register).
Done when: gofmt -l is clean, go vet and go test pass for your package(s).
Report: files, routes or hooks, test command and result, every difference from the Python version, anything unfinished.
Placement: this machine (local), the user named it.
