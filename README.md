# Nightjar

A public page showing the state and traffic of the websites I run, and the uptime monitor behind it.
Visitors see status, response times, 90 days of uptime, daily visits and incidents. Only the owner, with an API
key, can add or change a site.

**It was built by 32 different AI models, one feature each.** [Read how that went](#the-experiment), or go straight
to the [leaderboard](#agent-leaderboard).

- Checks: HTTP, TCP, DNS, TLS certificate expiry, and heartbeats from cron jobs
- Alerts by email, Slack and signed webhooks, silenced during maintenance windows
- Badges, Prometheus metrics, CSV and JSON exports, YAML config import and export
- Small: one Go binary, Postgres and nginx. The UI is plain HTML, CSS and JavaScript, with no build step and no CDN

## Quickstart

Needs Docker with Compose, and [just](https://github.com/casey/just).

```sh
just                  # build and start everything, wait until healthy
just key laptop       # create an API key and print it once
export NIGHTJAR_API_KEY=nj_...
just seed             # optional: demo monitors
just e2e              # smoke test against the running stack
just logs api worker  # follow logs
just check            # format, vet and compile the Go code
just down             # stop, keep the data
just nuke             # stop and delete the database
```

| URL | What |
| --- | --- |
| http://localhost:8088 | Public page |
| http://localhost:8088/admin/ | Admin: dashboard, incidents, settings, API reference. Asks for your key |
| http://localhost:8025 | Mailpit, which catches outgoing email |

## Putting it on a server

Compose reads settings from a `.env` file next to `docker-compose.yml`. Git ignores it.

```sh
SMTP_HOST=smtp.example.com      # without this, alerts only reach the local Mailpit
SMTP_PORT=587                   # STARTTLS; port 465 is not supported
SMTP_USER=...
SMTP_PASSWORD=...
SMTP_FROM=alerts@example.com
NIGHTJAR_CLIENT_IP_HEADER=CF-Connecting-IP   # behind Cloudflare; otherwise all visitors share one rate limit
COMPOSE_FILE=docker-compose.yml:compose.prod.yml   # two API copies, a Cloudflare Tunnel, no Mailpit
TUNNEL_TOKEN=...                # the tunnel must send your hostname to http://web:80
```

Then run `docker compose up -d --build --wait`.

Every port listens on localhost only. Without `compose.prod.yml`, put your own tunnel or TLS proxy in front of `WEB_PORT`. After the first start, add
an email channel under Settings and press "Send test".

## Architecture

```
 browser --> web (nginx) --/api/--> api (Go) ----> db (Postgres 17)
             static files                            ^
                                    worker (Go) -----+
                                      |  checks your sites when they are due
                                      |  opens and resolves incidents, sends alerts
                                      +- jobs: missed heartbeats, daily totals, pruning, Cloudflare visits
```

`api` and `worker` are the same binary. All state is in Postgres, so more than one `api` can run side by side. Run
one `worker`: two would check every site twice.

## Monitor types

A monitor has `name`, `type`, `target`, `interval_s` (min 10, default 60), `timeout_s`
(0 < x <= 60, default 10), `enabled`, and a free-form `config` object.

| type | target format | `config` keys |
| --- | --- | --- |
| `http` | full URL (`http://` or `https://`) | `method` (default `GET`), `expected_status` (a number or a list; default 200-399), `keyword` (must appear in the body), `headers` (object) |
| `tcp` | `host:port`, IPv6 as `[::1]:443` | — (connect success = up) |
| `dns` | hostname | `record_type` (`A` default; also `AAAA`, `CNAME`, `MX`, `TXT`, `NS`), `expected` (must match one answer), `nameserver` |
| `ssl` | `host` or `host:port` (default 443) | `warn_days` (default `14`) — down if the cert is invalid or expires within that window |
| `push` | label only (optional) | `token` (generated; kept when a later config leaves it out, `""` makes a new one), `grace_s` (default `60`) — passive: down if no heartbeat within `interval_s + grace_s` |

Keys shared by every type:

- `public`: set `true` to show the monitor on the status page. Monitors are private by default.
- `url`: the link shown there. The real `target` is never published.
- `analytics_site_tag`: the site's Cloudflare Web Analytics tag, to show its daily visits.

Redirects are followed for `http`. Push monitors have no check function; `POST/GET /api/push/{token}`
records the heartbeat, and the worker's sweep job marks silent ones down.

## API overview

All routes are under `/api`. 201 on create, 204 on delete, 404 when missing, 422 on validation errors,
datetimes as ISO-8601 UTC.

### Core & observability
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/healthz` | liveness |
| GET | `/readyz` | readiness — runs `SELECT 1`, 503 with the error if the DB is down |
| GET | `/metrics` | Prometheus text format (`nightjar_monitor_up`, `nightjar_monitor_latency_ms`, `nightjar_monitor_last_check_timestamp_seconds`, `nightjar_open_incidents`, `nightjar_monitors_total`, `nightjar_http_requests_total`, `nightjar_http_request_duration_seconds`) |
| GET | `/openapi.json` | the schema, shown at `/admin/api.html` |

Every `/api/*` response carries `X-Request-ID` (echoes a valid inbound one) and a JSON access-log line is
written per request.

### Monitors
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/monitors` | filters: `enabled`, `type` |
| POST | `/monitors` | validates `target` per type; generates `config.token` for `push` |
| GET | `/monitors/{id}` | |
| PATCH | `/monitors/{id}` | partial update |
| DELETE | `/monitors/{id}` | cascades to its check results, incidents, tags and maintenance windows |
| POST | `/monitors/{id}/pause` · `/resume` | flips `enabled` |
| GET | `/monitors/{id}/results` | recent check rows, `limit` 1–1000 (default 50) |
| GET | `/monitors/{id}/stats` | `window` = `24h`\|`7d`\|`30d`: checks, up_checks, uptime_pct, latency avg/p50/p95/p99/min/max |
| GET | `/monitors/{id}/history` | `window`, `buckets` 1–500 (default 48) → per-bucket uptime + avg latency |
| GET | `/monitors/{id}/tags` · PUT | PUT replaces the whole tag list (`{"tags": [...]}`) |
| GET | `/monitors/{id}/badge.svg` | Shields-style uptime badge; `window`, `label` |
| GET | `/monitors/{id}/status.svg` | current up/down badge; `label` |
| GET | `/stats/summary` | monitor counts by status, open incidents, 24h uptime |

### Incidents
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/incidents` | filters: `monitor_id`, `open` (bool), `limit` (default 50); includes `duration_s` |
| GET | `/incidents/{id}` | |
| POST | `/incidents/{id}/ack` | marks acknowledged |

A failed check is tried again after 5 seconds. If it fails twice, an incident opens; it resolves on the next success. The change is saved first, then
notifications go out.

### Notification channels
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/channels` | filters: `enabled`, `type` |
| POST | `/channels` | `config` validated per type |
| GET | `/channels/{id}` · PATCH · DELETE | PATCH re-validates the effective type + config |
| POST | `/channels/{id}/test` | sends a sample message, returns `{ok, error}` |
| GET | `/channels/{id}/deliveries` | last 50 send attempts with errors |

### Tags, maintenance, status page
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/tags` | every tag with monitor count and up/down tallies |
| GET | `/tags/{tag}/monitors` | monitors carrying that tag |
| GET | `/maintenance` | filter: `active` (bool) |
| POST | `/maintenance` | `starts_at`, `ends_at`, optional `monitor_id` (null = global), `reason` |
| GET | `/maintenance/{id}` · DELETE | |
| GET | `/status` | public status page feed: overall state, per-site uptime and visits for 90 days, incidents without their cause |

### Config, exports, retention, push, API keys
| Method | Path | Notes |
| --- | --- | --- |
| GET | `/config/export` | all monitors + channels as YAML |
| POST | `/config/import` | YAML body; query flags `dry_run`, `prune`; returns created/updated/deleted/unchanged per section |
| GET | `/export/results` | `monitor_id`, `since`, `until`, `format` = `csv`\|`json` |
| GET | `/export/incidents` | `format` = `csv`\|`json` |
| GET | `/retention` | configured day windows + stored row counts |
| POST | `/retention/run` | prune now, returns deleted counts |
| GET/POST | `/push/{token}` | heartbeat; query `status` = `up`\|`down`, `msg` |
| GET | `/api-keys` | |
| POST | `/api-keys` | returns the plaintext key **once** |
| DELETE | `/api-keys/{id}` | revokes (keeps the row) |

## Notifications

Channels are rows in `notification_channels`; the dispatcher sends on `incident.opened` and
`incident.resolved` to every enabled channel, and logs each attempt (success or error) to
`notification_log`, readable via `/channels/{id}/deliveries`.

| type | required `config` | optional |
| --- | --- | --- |
| `email` | `to` (comma-separated, must contain `@`) | SMTP server from env — see table below; sends plain-text + HTML |
| `webhook` | `url` (`http`/`https`) | `secret` → `X-Nightjar-Signature: sha256=…` HMAC of the JSON body |
| `slack` | `webhook_url` | `channel`, `username` — Block Kit message with 🟥/🟩 header |

Every channel gets the same message: `{event, monitor, incident, text}`.

**Maintenance windows suppress notifications only.** Checks still run and incidents still open and
resolve during a window — nothing is silenced in the data, and no channel fires while a global or
monitor-specific window covers the moment.

## Authentication

Everything under `/api` needs an `X-API-Key` header except `/api/status`, `/api/healthz`,
`/api/push/{token}` and the badges of monitors marked `public`. Create the first key on the server:

```sh
just key laptop      # prints nj_... once: only the SHA-256 hash is stored
curl -X POST localhost:8000/api/monitors -H "X-API-Key: nj_..." -H 'Content-Type: application/json' \
     -d '{"name":"site","type":"http","target":"https://example.com"}'
```

`DELETE /api/api-keys/{id}` marks the key revoked rather than erasing it, and `last_used_at` is updated on
each accepted request. The UI reads a key from `localStorage["nightjar_api_key"]` and sends it on every
request. Set `NIGHTJAR_REQUIRE_AUTH=false` only for local development.

Requests are also rate limited per client (token bucket, keyed by the visitor's address):
`X-RateLimit-Remaining` on responses, `429` + `Retry-After` when exhausted.

## Environment variables

| Variable | Default | Used by |
| --- | --- | --- |
| `DATABASE_URL` | `postgres://nightjar:nightjar@localhost:5432/nightjar` | `api`, `worker`, `key` |
| `NIGHTJAR_ADDR` | `:8000` | `api`: listen address |
| `WORKER_TICK_S` | `5` | `worker` — seconds between ticks |
| `SMTP_HOST` | `localhost` | email notifier — compose sets `mailpit` |
| `SMTP_PORT` | `1025` | email notifier |
| `SMTP_USER` | unset | email notifier — when set, STARTTLS + login |
| `SMTP_PASSWORD` | `""` | email notifier |
| `SMTP_FROM` | `nightjar@localhost` | email notifier — `From:` header |
| `NIGHTJAR_REQUIRE_AUTH` | `true` | apikeys middleware — `false` opens the whole API |
| `NIGHTJAR_CLIENT_IP_HEADER` | unset | rate limit and audit log — e.g. `CF-Connecting-IP`; set it only when all traffic comes through that proxy |
| `CLOUDFLARE_ACCOUNT_ID` / `CLOUDFLARE_API_TOKEN` | unset | traffic job — token needs Account Analytics: Read; without them no visits are fetched |
| `RATE_LIMIT_PER_MIN` | `600` | ratelimit middleware — `0` disables |
| `RETENTION_DAYS` | `30` | retention job — age of pruned check results; daily uptime totals are kept |
| `AUDIT_RETENTION_DAYS` | `90` | audit log: age of pruned entries |
| `INCIDENT_RETENTION_DAYS` | `365` | retention job — age of pruned **resolved** incidents |
| `API_PORT` / `WEB_PORT` / `MAIL_PORT` | `8000` / `8088` / `8025` | docker-compose host port mappings |
| `NIGHTJAR_URL` | `http://localhost:8000` | `ctl`, `seed`, `scripts/e2e.sh` |
| `NIGHTJAR_API_KEY` | unset | `ctl`, `seed`, `scripts/e2e.sh` |
| `MAILPIT_URL` | `http://localhost:8025` | `scripts/e2e.sh` |

## Command line

`nightjar ctl` manages a running instance over its API.

```sh
just ctl ls
just ctl add blog http https://example.com --interval 60
just ctl incidents --open
just ctl export > nightjar.yaml
just ctl import - --dry-run < nightjar.yaml
```

`just ctl --help` lists the rest: `rm`, `pause`, `resume` and `status`.

## Project layout

```
api/main.go            commands: api, worker, key, seed, ctl, health
api/internal/core      database, schema, routing, worker loop, events
api/internal/httpd     API keys, audit log, rate limit, access log
api/internal/status    the public feed
api/internal/<name>    one package per feature
web/                   public page; web/admin/ is the owner's area
orchestration/         the specs given to the models, and the launch scripts
scripts/e2e.sh         smoke test
```

A feature is a package with a `Register(*core.App)` function, added to the list in `api/main.go`. Through `App` it can
add routes (`Handle`), check types (`Checks`), notifiers (`Notifiers`), periodic work (`Job`), and react to results
(`OnResult`) and incidents (`OnIncident`). [`AGENTS.md`](AGENTS.md) has the rules. A new check type also has to be
allowed in `internal/monitors` and `internal/configio`.

## Known limits

- The rate limit is counted per process: it resets on restart, and N copies of the API allow N times the limit.
- Port 8000 is published on localhost only. Anyone who can reach it directly can fake `X-Forwarded-For`.
- Upgrading from the Python version starts with an empty database: Compose uses a new `nightjar_pgdata` volume and
  leaves the old one alone. Move monitors across with the YAML export and import.

## The experiment

Can a single "master" agent split a real end-to-end service into features, hand **one feature to each of
32 different models**, run them in parallel without them trampling each other, review what comes back,
and ship something that starts with one command?

- **Coordinator:** Claude Code (Claude Opus 5.5) planned the system, wrote the shared foundation, wrote
  one spec per feature, dispatched workers, reviewed every hand-off, fixed what review caught, and ran
  the final verification.
- **Workers:** every usable model on the [OpenCode Go](https://opencode.ai) plan, each running in its own
  [pi](https://github.com/earendil-works/pi) coding-agent pane.
- **Orchestrator:** [Orca](https://github.com/stablyai/orca) — terminals split into visible 2x2 panes,
  a task per spec, `worker_done` reports waking the coordinator. At most **4 agents at a time**.
- **Product:** **Beacon**, since renamed Nightjar: an uptime and incident monitor on `docker compose`.

This section describes that first build, in Python. It is kept as it was under the
[`python-original`](https://github.com/cryskram/nightjar/tree/python-original) tag, and file names below refer to it.

### How it was orchestrated

1. **Foundation first (coordinator).** DB layer, models, event bus, plugin auto-discovery
   (`beacon/features|checks|notify/*`), worker loop, test fixtures, compose, justfile and
   [`AGENTS.md`](https://github.com/cryskram/nightjar/blob/python-original/AGENTS.md) — the house rules every worker read first: *you own only these files;
   never edit shared ones; ask instead*.
2. **One spec per feature** — see [`orchestration/specs/`](orchestration/specs). Each names the files the
   model owns, the contract it plugs into, and a "done when" test command.
3. **Waves of up to 4 panes** via [`orchestration/launch_wave.sh`](orchestration/launch_wave.sh) /
   [`add_pane.sh`](orchestration/add_pane.sh): open a pi pane on a model, create the Orca task, bind it.
4. **Review on every hand-off**, full test suite after every wave (2 → 57 → 112 → … → 225 tests).
5. **Final verification from a wiped volume:** `just nuke && just up && just seed && just e2e`.

The site's "How it was built" page (`/agents.html`) shows the same map.

#### What went wrong (and what the coordinator did)

- **iceman-contributor-free** spent ~80 minutes and 347k output tokens *describing* the tool call it
  needed to make ("I'll call functions.bash. But I can't. This is bad.") and never made one.
  Closed; the Settings UI was reassigned to **kimi-k3.1-pro**, which shipped it.
- **The OpenCode Go 5-hour usage limit** is account-wide: it hit after ~11 tasks and stalled wave 3.
  Orchestration paused overnight; `hy4`'s maintenance task was rerun after the reset.
- **qwen3.7-plus** stalled on a bare `Error: {}`. Panes the coordinator created are "external" to Orca,
  so Orca's `send`/`interrupt` didn't reach it — typing into its pane did.
- **The coordinator itself** skipped spec 16 (audit) in wave 4 and only noticed at the end.
  gpt-5.6-luna built it in a late wave 9.
- **Review fixes** (tests updated to pin the safe behaviour):
  - `apikeys.py` (kimi-k3): with auth on, *reads* of secrets (`/config/export`, `/channels`,
    `/api-keys`, `/audit`) were still open. Now they need a key.
  - `ratelimit.py` (mimo-v2.6-flash): trusted the *first* `X-Forwarded-For` hop, which the client
    controls. Now it uses the hop nginx appends.
  - `ssl.py` (minimax-m4): expired certificates printed "-3 days left". Now "expired 3 days ago".

### The second round: Python to Go

The Python API and worker used 78 MB and 70 MB of memory, more than a 2 GB server should spend on them next to
Postgres. The backend was rewritten in Go as one binary. The coordinator (Claude Opus 5.6) wrote the core, the
access control, the public status feed and the new UI. Two models from the first round ported the features in
parallel, from the specs in [`orchestration/specs-go/`](orchestration/specs-go).

| Model | Packages |
| --- | --- |
| `muse-ember-1.1` | `checks`, `push`, `notify`, `maintenance`, `metrics`, `traffic` |
| `deepseek-v4.1-flash` | `monitors`, `tags`, `incidents`, `stats`, `badges`, `export`, `retention`, `configio`, `ctl` |

## Agent leaderboard

Ranked by the coordinator's review. **Tiers** are the signal; order inside a tier is a tiebreak.

**Rubric**
1. *Gate:* delivered its files, its tests pass, and the stack still passes e2e.
2. *Minus:* a defect the coordinator had to fix in review (security issues weigh most).
3. *Minus:* needed a rescue (stall, protocol slip) — or never delivered (**F**).
4. *Tiebreak:* depth of tests for the spec, then tokens / minutes / cost. Specs differ in size,
   so cross-row comparisons are rough.

**Tiers:** **S** clean and outstanding · **A** clean, strong tests or very efficient ·
**B** clean, unremarkable or expensive for the size · **C** shipped, but needed a fix or a rescue ·
**F** did not deliver.

| # | Tier | Model | Spec | Input | Output | Cache read | Est. cost | Min | Tests | Review notes |
|--:|:-:|---|---|--:|--:|--:|--:|--:|--:|---|
| 1 | S | `kimi-k3.1-pro` | 02 HTTP check | 97k | 6k | 1.25M | $0.502 | 2.6 | 7 | Clean first pass; later rescued spec 29 too |
| 2 | S | `deepseek-v4-pro` | 01 Monitors CRUD | 64k | 12k | 494k | $0.077 | 3.1 | 19 | Core API everyone built on; most tests; cheap |
| 3 | S | `claude-haiku-5-5` | 08 Push heartbeats | 0k | 6k | 522k | $0.015 | 1.0 | 6 | Fastest delivery (1 min), smallest diff, no fixes |
| 4 | S | `kimi-k3.1-pro` | 29 Settings UI (rescue) | 144k | 27k | 1.86M | $0.930 | 6.0 | – | XSS-safe by construction, sends API key; not browser-tested |
| 5 | A | `gpt-5.6-luna` | 16 Audit log | 0k | 13k | 3.16M | $0.101 | 6.5 | 6 | Real end-to-end actor test; most tokens of any agent |
| 6 | A | `grok-4.7` | 07 DNS check | 81k | 29k | 1.01M | $0.838 | 5.3 | 13 | Thorough tests; 2nd priciest |
| 7 | A | `subq-savant-1.4-free` | 30 beaconctl CLI | 85k | 22k | 994k | $0.000 | 7.7 | 16 | Free model, 16 tests |
| 8 | A | `auto (router)` | 31 e2e script | 82k | 7k | 801k | $0.011 | 2.1 | – | Passed all 13 live checks first run |
| 9 | A | `qwen3.8-max` | 11 Email notifier | 0k | 4k | 412k | $0.240 | 3.2 | 8 | Mailpit delivery verified live |
| 10 | A | `glm-5.4` | 05 TCP check | 37k | 3k | 351k | $0.159 | 1.7 | 8 | Under 2 min |
| 11 | A | `deepseek-v4.1-flash` | 20 Retention | 42k | 5k | 381k | $0.010 | 1.6 | 5 | 1.6 min for ~$0.01 |
| 12 | B | `step-5` | 14 Tags | 117k | 9k | 878k | $0.230 | 2.6 | 7 | Clean |
| 13 | B | `glm-5.3` | 18 CSV/JSON export | 48k | 12k | 1.09M | $0.401 | 7.0 | 7 | Clean; 7 min |
| 14 | B | `hy4-flash` | 22 Observability | 60k | 6k | 591k | $0.008 | 2.6 | 7 | Clean; hit usage limit once, recovered |
| 15 | B | `longcat-2.5` | 13 Status page API | 97k | 21k | 1.06M | $0.061 | 8.5 | 6 | Clean; slowish (8.5 min) |
| 16 | B | `glm-5.3-flash` | 21 SVG badges | 63k | 10k | 881k | $0.041 | 7.7 | 6 | Clean; 7.7 min for 98 lines |
| 17 | B | `gemini-4-argon` | 09 Channels + webhook | 83k | 14k | 342k | $0.689 | 4.2 | 5 | Clean; pricey for 5 tests |
| 18 | B | `mimo-v2.6-pro` | 10 Slack notifier | 46k | 11k | 295k | $0.030 | 3.7 | 6 | Clean; hit usage limit after finishing |
| 19 | B | `gpt-6-luna` | 04 Uptime stats | 2k | 24k | 2.85M | $0.066 | 5.2 | 7 | Clean; 3M tokens for 151 lines |
| 20 | B | `minimax-m3` | 17 Prometheus metrics | 119k | 27k | 1.56M | $0.162 | 6.8 | 5 | Clean |
| 21 | B | `qwen4-max` | 03 Incidents | 0k | 9k | 400k | $0.202 | 2.4 | 4 | Works, but thinnest tests on a core feature |
| 22 | B | `hy4` | 12 Maintenance windows | 203k | 13k | 1.24M | $0.253 | 6.2 | 8 | 1st run killed by usage limit, rerun clean |
| 23 | B | `minimax-m3.1-flash` | 24 Seed data | 134k | 27k | 1.80M | $0.063 | 9.1 | 4 | Works; ~2M tokens and 9 min for a seed script |
| 24 | B | `muse-spark-1.3` | 25 Dashboard UI | 39k | 5k | 232k | $0.005 | 1.3 | – | XSS-clean; 1.3 min |
| 25 | B | `muse-spark-1.2` | 26 Monitor detail UI | 75k | 15k | 694k | $0.012 | 1.6 | – | XSS-clean; biggest UI file |
| 26 | B | `muse-ember-1.1` | 27 Status page UI | 60k | 7k | 413k | $0.000 | 1.1 | – | XSS-clean |
| 27 | B | `beam` | 28 Incidents UI | 43k | 5k | 486k | $0.000 | 1.5 | – | XSS-clean |
| 28 | C | `qwen3.8-flash` | 32 README | 0k | 23k | 2.23M | $0.068 | 7.1 | – | Good README; first worker_done missing task id |
| 29 | C | `minimax-m4` | 06 SSL check | 51k | 12k | 773k | $0.118 | 2.9 | 7 | Fix: expired certs printed negative days left |
| 30 | C | `qwen3.7-plus` | 19 YAML config io | 0k | 11k | 469k | $0.083 | 12.1 | 10 | Stalled on Error {}; coordinator typed into its pane |
| 31 | C | `mimo-v2.6-flash` | 23 Rate limiting | 50k | 16k | 443k | $0.013 | 10.1 | 8 | Fix: trusted first X-Forwarded-For hop (spoofable) |
| 32 | C | `kimi-k3` | 15 API keys / auth | 128k | 14k | 2.21M | $1.252 | 4.3 | 9 | Fix: secrets readable without key; priciest agent |
| 33 | F | `iceman` | 29 Settings UI | 23k | 347k | 46k | $0.000 | 79.9 | – | Never emitted a tool call; ~80 min, 0 files; closed |
| | | **Total (34 sessions)** | | **2.07M** | **771k** | **32.22M** | **$6.64** | | | |

**Reading the numbers**
- **Est. cost** is pi's estimate at each provider's list price (`totalFromProvider: false` in every
  session log). The real spend was the flat OpenCode Go subscription; free/contributor models show $0.
- **Cache read** dominates the token totals; input and output are the meaningful "work" columns.
- **Min** is wall-clock from the session's first to last event, including waiting on the usage limit.
- **kimi-k3.1-pro** appears twice (two separate tasks). **hy4** sums its stalled run and its rerun.
- **auto** is OpenCode's router; which model actually served it is not recorded.
- Not included: the coordinator's own usage (Claude Code, not pi), and models with no usable endpoint
  (`hy3` not in the plan, `hy4-preview` retired).

**Honest limits of this ranking**
- The review was targeted, not line-by-line for all 32 modules: an XSS sweep of every UI interpolation,
  a closer read of the security-sensitive modules (auth, rate limit, audit, config export), ruff
  (`E,F,B,S`: every worker module is clean), the full test suite (225 passing) and the live e2e run.
- The UI pages have no automated tests; they were checked for XSS and served/loaded, not clicked through.
- The coordinator is a Claude model ranking, among others, a Claude model (`claude-haiku-5-5`, S tier on
  1 minute / $0.015 / zero fixes). Judge that one with the evidence, not the vibe.
