import hashlib
import re
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from beacon.db import SessionLocal  # noqa: E402
from beacon.features.apikeys import APIKey, mint
from beacon.main import app
from beacon.models import Monitor
from scripts import create_key


@pytest.fixture
def locked(monkeypatch):
    """The default outside tests: nothing set, auth on."""
    monkeypatch.delenv("BEACON_REQUIRE_AUTH")


@pytest.fixture
def key(db):
    _, secret = mint(db, "primary")
    db.commit()
    return secret


def _create_key(client, name="primary"):
    return client.post("/api/api-keys", json={"name": name})


def _monitor_payload():
    return {"name": "site", "type": "http", "target": "https://example.com"}


def test_create_list_and_revoke(client, db):
    created = _create_key(client)
    assert created.status_code == 201
    body = created.json()
    assert set(body) == {"id", "name", "key"}
    assert body["name"] == "primary"
    assert body["key"].startswith("bk_")

    listed = client.get("/api/api-keys")
    assert listed.status_code == 200
    assert len(listed.json()) == 1
    assert listed.json()[0]["prefix"] == body["key"][:8]
    assert listed.json()[0]["revoked"] is False

    assert client.delete(f"/api/api-keys/{body['id']}").status_code == 204
    assert client.delete("/api/api-keys/9999").status_code == 404
    db.expire_all()
    assert db.get(APIKey, body["id"]).revoked is True


def test_secret_and_hash_are_never_listed(client):
    key = _create_key(client).json()["key"]
    response = client.get("/api/api-keys")
    assert set(response.json()[0]) == {"id", "name", "prefix", "created_at", "last_used_at", "revoked"}
    assert key not in response.text
    assert hashlib.sha256(key.encode()).hexdigest() not in response.text


PUBLIC = {"/api/status", "/api/healthz", "/api/push/{token}"}


def test_every_route_needs_a_key_except_the_public_ones(client, locked):
    spec = app.openapi()["paths"]
    assert PUBLIC <= set(spec)
    routes = [(m.upper(), p) for p, methods in spec.items() for m in methods]
    routes += [("GET", "/api/docs"), ("GET", "/api/openapi.json"), ("GET", "/api/not-a-route")]
    for method, path in routes:
        code = client.request(method, re.sub(r"{.*?}", "1", path)).status_code
        assert (code == 401) is (path not in PUBLIC), (method, path, code)


@pytest.mark.parametrize("path", ["/api/status/", "/api/status/../monitors", "/api/healthz/x", "/api//monitors", "/api/push"])
def test_lookalike_paths_stay_locked(client, locked, path):
    assert client.get(path, follow_redirects=False).status_code == 401


def test_bad_empty_and_revoked_keys_are_rejected(client, db, locked, key):
    assert client.get("/api/monitors", headers={"X-API-Key": key}).status_code == 200
    for bad in ("", "bk_wrong", key[:8], key + "x"):
        assert client.get("/api/monitors", headers={"X-API-Key": bad}).status_code == 401
    db.query(APIKey).one().revoked = True
    db.commit()
    assert client.get("/api/monitors", headers={"X-API-Key": key}).status_code == 401


def test_valid_key_can_write_and_records_last_use(client, db, locked, key):
    response = client.post("/api/monitors", json=_monitor_payload(), headers={"X-API-Key": key})
    assert response.status_code == 201
    db.expire_all()
    assert db.query(APIKey).one().last_used_at is not None


def test_strangers_cannot_mint_the_first_key(client, locked):
    assert _create_key(client).status_code == 401


def test_push_needs_only_its_token(client, db, locked):
    db.add(Monitor(name="cron", type="push", target="push", config={"token": "tok1", "grace_s": 60}))
    db.commit()
    assert client.post("/api/push/tok1").status_code == 200
    assert client.post("/api/push/nope").status_code == 404


def test_create_key_script_prints_a_working_key(client, locked, capsys):
    assert create_key.main(["laptop"]) == 0
    secret = capsys.readouterr().out.strip()
    assert client.get("/api/monitors", headers={"X-API-Key": secret}).status_code == 200
    with SessionLocal() as db:
        assert db.query(APIKey).one().name == "laptop"
    assert create_key.main([]) == 2
