# Nightjar: uptime and incident monitoring.  `just` = build + start everything.
default: up

# Build and start the whole stack, wait until healthy
up:
    docker compose up -d --build --wait
    @echo "Public page http://localhost:${WEB_PORT:-8088} | Admin http://localhost:${WEB_PORT:-8088}/admin/ | Mail http://localhost:${MAIL_PORT:-8025}"

down:
    docker compose down

# Stop and wipe the database volume
nuke:
    docker compose down -v

logs *svc:
    docker compose logs -f {{svc}}

# Format, vet and compile the Go code
check:
    cd api && test -z "$(gofmt -l .)" && go vet ./... && go build -o /dev/null .

# Create an API key and print it once
key name:
    @docker compose exec -T api /nightjar key {{quote(name)}}

# Load demo monitors + an email channel into the running stack (needs NIGHTJAR_API_KEY)
seed:
    docker compose exec -T -e NIGHTJAR_API_KEY api /nightjar seed

# Manage monitors from the terminal, e.g. `just ctl ls` (needs NIGHTJAR_API_KEY)
ctl *args:
    @docker compose exec -T -e NIGHTJAR_API_KEY api /nightjar ctl {{args}}

# End-to-end smoke test against the running stack (needs NIGHTJAR_API_KEY)
e2e:
    bash scripts/e2e.sh
