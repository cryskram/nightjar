from datetime import date, datetime, timedelta, timezone

from beacon.features.dailyuptime import DailyUptime, rollup
from beacon.features.retention import prune
from beacon.models import CheckResult, Monitor

NOW = datetime(2025, 3, 31, 0, 2, tzinfo=timezone.utc)


def _seed(db, *checks):
    m = Monitor(name="m", type="http", target="https://example.test")
    db.add(m)
    db.flush()
    db.add_all(CheckResult(monitor_id=m.id, ts=ts, ok=ok) for ts, ok in checks)
    db.flush()
    return m


def _totals(db):
    db.flush()
    return {r.day: (r.checks, r.up) for r in db.query(DailyUptime)}


def test_days_split_at_utc_midnight_and_rerun_changes_nothing(db):
    _seed(db, (NOW - timedelta(minutes=3), True), (NOW - timedelta(minutes=2), False), (NOW, True))
    expected = {date(2025, 3, 30): (1, 1), date(2025, 3, 31): (2, 1)}
    rollup(db, NOW)
    assert _totals(db) == expected
    rollup(db, NOW)
    assert _totals(db) == expected


def test_totals_survive_pruning_even_on_the_first_run(db):
    old = NOW - timedelta(days=40)
    _seed(db, (old, True), (old + timedelta(minutes=5), False))
    prune(db, NOW)
    assert db.query(CheckResult).count() == 0
    assert _totals(db) == {old.date(): (2, 1)}


def test_partly_pruned_days_keep_their_full_totals(db):
    yesterday = NOW - timedelta(hours=5)
    m = _seed(db, (yesterday, True), (yesterday + timedelta(hours=1), True), (NOW, True))
    rollup(db, NOW)
    db.query(CheckResult).filter(CheckResult.ts == yesterday).delete()
    rollup(db, NOW)
    assert _totals(db)[yesterday.date()] == (2, 2)
    db.delete(m)
    db.flush()
    db.expire_all()
    assert db.query(DailyUptime).count() == 0
