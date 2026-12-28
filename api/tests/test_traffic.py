import json
import re
from datetime import date, timedelta

import httpx
import pytest

from beacon.features import traffic
from beacon.features.traffic import DailyVisits, sync
from beacon.models import Monitor

TODAY = date(2025, 3, 31)
TAG = "a" * 32


@pytest.fixture
def site(db):
    m = Monitor(name="m", type="http", target="https://example.test", config={"analytics_site_tag": TAG})
    db.add(m)
    db.commit()
    return m


def _cloudflare(data, calls):
    """A stand-in for Cloudflare that, like the real one, omits days without visits."""
    def handler(request):
        query = json.loads(request.content)["query"]
        assert TAG in query and "acct" in query
        start, end = (date.fromisoformat(d) for d in re.findall(r'date_[gl]eq: "(.*?)"', query))
        calls.append((start, end))
        groups = [{"count": v * 2, "sum": {"visits": v}, "dimensions": {"date": d.isoformat()}}
                  for d, v in data.items() if start <= d <= end]
        return httpx.Response(200, json={"errors": None, "data": {"viewer": {"accounts": [
            {"rumPageloadEventsAdaptiveGroups": groups}]}}})
    return httpx.Client(transport=httpx.MockTransport(handler))


def _visits(db):
    db.flush()
    return {r.day: (r.visits, r.views) for r in db.query(DailyVisits)}


def test_first_sync_reads_all_history_and_zero_fills_only_after_the_first_visit(db, site):
    calls = []
    first = TODAY - timedelta(days=20)
    sync(db, _cloudflare({first: 3, TODAY: 5}, calls), "acct", site, TODAY)

    stored = _visits(db)
    assert min(stored) == first and len(stored) == 21
    assert stored[first] == (3, 6) and stored[TODAY] == (5, 10)
    assert stored[TODAY - timedelta(days=1)] == (0, 0)
    assert calls[0][1] == TODAY and calls[-1][0] == TODAY - timedelta(days=89)
    assert all((end - start).days < 7 for start, end in calls)


def test_later_syncs_refresh_only_the_last_week(db, site):
    sync(db, _cloudflare({TODAY - timedelta(days=20): 3}, []), "acct", site, TODAY)
    calls = []
    sync(db, _cloudflare({TODAY: 8}, calls), "acct", site, TODAY)
    assert calls == [(TODAY - timedelta(days=6), TODAY)]
    assert _visits(db)[TODAY] == (8, 16)
    assert _visits(db)[TODAY - timedelta(days=20)] == (3, 6)


def test_no_visits_yet_stores_nothing(db, site):
    sync(db, _cloudflare({}, []), "acct", site, TODAY)
    assert _visits(db) == {}


def test_job_needs_credentials_and_survives_api_errors(db, site, monkeypatch):
    calls = []

    def post(self, url, **kwargs):
        calls.append(url)
        return httpx.Response(200, json={"data": None, "errors": [{"message": "nope"}]},
                              request=httpx.Request("POST", url))

    monkeypatch.setattr(httpx.Client, "post", post)
    monkeypatch.delenv("CLOUDFLARE_API_TOKEN", raising=False)
    traffic.sync_job(db)
    assert calls == []

    monkeypatch.setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
    monkeypatch.setenv("CLOUDFLARE_API_TOKEN", "t")
    traffic.sync_job(db)
    assert calls == [traffic.API] and _visits(db) == {}


@pytest.mark.parametrize("tag", [None, "", 5, "A" * 32, 'a"} evil', "a" * 33])
def test_malformed_tags_are_ignored(tag):
    assert traffic.site_tag(Monitor(config={"analytics_site_tag": tag})) is None
