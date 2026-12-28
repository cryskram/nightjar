# Beacon: uptime & incident monitoring.  `just` = build + start everything.
default: up

# Build and start the whole stack, wait until healthy
up:
    docker compose up -d --build --wait
    @echo "UI http://localhost:8088 | API docs http://localhost:8000/api/docs | Mail http://localhost:8025"

down:
    docker compose down

# Stop and wipe the database volume
nuke:
    docker compose down -v

logs *svc:
    docker compose logs -f {{svc}}

# Unit tests on SQLite (local venv)
test:
    cd api && ../.venv/bin/python -m pytest

# Create the local venv for `just test`
venv:
    uv venv .venv && uv pip install --python .venv/bin/python -r api/requirements.txt

# Create an API key and print it once
key name:
    @docker compose exec -T api python -m scripts.create_key {{quote(name)}}

# Load demo monitors + an email channel into the running stack (needs BEACON_API_KEY)
seed:
    docker compose exec -T -e BEACON_API_KEY api python scripts/seed.py

# End-to-end smoke test against the running stack (needs BEACON_API_KEY)
e2e:
    bash scripts/e2e.sh
