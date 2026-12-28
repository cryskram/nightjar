"""Public status page API: GET /status (read-only, no auth). Never expose targets, config or raw errors here."""
from datetime import datetime, timedelta

from fastapi import APIRouter, Depends
from sqlalchemy import func, select
from sqlalchemy.orm import Session

from ..db import get_db, utcnow
from ..models import CheckResult, Incident, Monitor
from .dailyuptime import DailyUptime, count_checks, midnight
from .traffic import DailyVisits, site_tag

try:
    from . import maintenance
except ImportError:
    maintenance = None

router = APIRouter(tags=["statuspage"])

DAYS = 90


def _uptime(checks: int, up: int) -> float | None:
    return round(up * 100 / checks, 2) if checks else None


def _status(m: Monitor, now: datetime) -> str:
    """The stored status, or unknown once checks have stopped arriving."""
    if m.last_checked_at is None or (now - m.last_checked_at).total_seconds() > 3 * m.interval_s + 60:
        return "unknown"
    return m.status


def _overall(statuses: list[str]) -> str:
    down = statuses.count("down")
    if down:
        return "major_outage" if down * 2 >= len(statuses) else "degraded"
    return "unknown" if not statuses or "unknown" in statuses else "operational"


def _public_url(m: Monitor) -> str | None:
    url = (m.config or {}).get("url")
    return url if isinstance(url, str) and url.startswith(("https://", "http://")) else None


def _incident(inc: Incident, name: str, now: datetime) -> dict:
    return {
        "id": inc.id,
        "monitor_id": inc.monitor_id,
        "monitor_name": name,
        "started_at": inc.started_at,
        "resolved_at": inc.resolved_at,
        "duration_s": ((inc.resolved_at or now) - inc.started_at).total_seconds(),
    }


@router.get("/status")
def status(db: Session = Depends(get_db)):
    now = utcnow()
    today = now.date()
    first = today - timedelta(days=DAYS - 1)
    dates = [first + timedelta(days=i) for i in range(DAYS)]

    monitors = [m for m in db.scalars(
        select(Monitor).where(Monitor.enabled.is_(True)).order_by(Monitor.id)
    ).all() if (m.config or {}).get("public") is True]
    names = {m.id: m.name for m in monitors}
    ids = list(names)

    uptime = {(r.monitor_id, r.day): (r.checks, r.up) for r in db.scalars(
        select(DailyUptime).where(DailyUptime.monitor_id.in_(ids), DailyUptime.day >= first, DailyUptime.day < today))}
    until = now + timedelta(microseconds=1)
    uptime |= {(monitor_id, today): c for monitor_id, c in count_checks(db, midnight(today), until).items()}
    last_24h = count_checks(db, now - timedelta(hours=24), until)
    latency = dict(db.execute(
        select(CheckResult.monitor_id, func.avg(CheckResult.latency_ms))
        .where(CheckResult.ts >= now - timedelta(hours=24), CheckResult.ts <= now, CheckResult.ok.is_(True))
        .group_by(CheckResult.monitor_id)).all())
    visits = {(r.monitor_id, r.day): r.visits for r in db.scalars(
        select(DailyVisits).where(DailyVisits.monitor_id.in_(ids), DailyVisits.day >= first))}

    sites = []
    for m in monitors:
        days = [uptime.get((m.id, d), (0, 0)) for d in dates]
        site = {
            "id": m.id,
            "name": m.name,
            "url": _public_url(m),
            "status": _status(m, now),
            "last_checked_at": m.last_checked_at,
            "latency_ms": round(latency[m.id]) if latency.get(m.id) is not None else None,
            "uptime_24h": _uptime(*last_24h.get(m.id, (0, 0))),
            "uptime_90d": _uptime(sum(c for c, _ in days), sum(up for _, up in days)),
            "counts_visits": site_tag(m) is not None,
            "days": [{"date": d.isoformat(), "uptime_pct": _uptime(*c), "visits": visits.get((m.id, d))}
                     for d, c in zip(dates, days, strict=True)],
        }
        if maintenance is not None:
            site["in_maintenance"] = maintenance.in_maintenance(db, m.id)
        sites.append(site)

    incidents = select(Incident).where(Incident.monitor_id.in_(ids))
    ongoing = db.scalars(incidents.where(Incident.resolved_at.is_(None))
                         .order_by(Incident.started_at.desc(), Incident.id.desc())).all()
    recent = db.scalars(incidents.where(Incident.resolved_at >= midnight(first))
                        .order_by(Incident.resolved_at.desc(), Incident.id.desc()).limit(10)).all()

    return {
        "overall": _overall([s["status"] for s in sites]),
        "updated_at": now.isoformat(),
        "monitors": sites,
        "open_incidents": [_incident(i, names[i.monitor_id], now) for i in ongoing],
        "recent_incidents": [_incident(i, names[i.monitor_id], now) for i in recent],
    }
