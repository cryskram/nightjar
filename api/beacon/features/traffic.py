"""Daily visits per site, copied from Cloudflare Web Analytics.

Set CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN (Account Analytics: Read), then put the site's
Web Analytics tag in its monitor config as `analytics_site_tag`.
"""
import json
import logging
import os
import re
from datetime import date, timedelta

import httpx
from sqlalchemy import ForeignKey, func, select
from sqlalchemy.orm import Mapped, Session, mapped_column

from ..db import Base, utcnow
from ..jobs import job
from ..models import Monitor

log = logging.getLogger("beacon.traffic")

API = "https://api.cloudflare.com/client/v4/graphql"
HISTORY_DAYS = 90
CHUNK_DAYS = 7  # Cloudflare keeps unsampled events for 7 days
_TAG = re.compile(r"[0-9a-f]{32}")


class DailyVisits(Base):
    __tablename__ = "daily_visits"
    monitor_id: Mapped[int] = mapped_column(ForeignKey("monitors.id", ondelete="CASCADE"), primary_key=True)
    day: Mapped[date] = mapped_column(primary_key=True)
    visits: Mapped[int]
    views: Mapped[int]


def site_tag(monitor: Monitor) -> str | None:
    tag = (monitor.config or {}).get("analytics_site_tag")
    return tag if isinstance(tag, str) and _TAG.fullmatch(tag) else None


def _query(account: str, tag: str, start: date, end: date) -> str:
    where = (f"siteTag: {json.dumps(tag)}, date_geq: {json.dumps(start.isoformat())}, "
             f"date_leq: {json.dumps(end.isoformat())}")
    return (f"{{ viewer {{ accounts(filter: {{accountTag: {json.dumps(account)}}}) {{ "
            f"rumPageloadEventsAdaptiveGroups(limit: 100, filter: {{{where}}}) "
            f"{{ count sum {{ visits }} dimensions {{ date }} }} }} }} }}")


def fetch(client: httpx.Client, account: str, tag: str, start: date, end: date) -> dict[date, tuple[int, int]]:
    """{day: (visits, views)} for the days Cloudflare has data for."""
    response = client.post(API, json={"query": _query(account, tag, start, end)})
    response.raise_for_status()
    body = response.json()
    if body.get("errors"):
        raise RuntimeError(body["errors"][0].get("message", "unknown GraphQL error"))
    groups = body["data"]["viewer"]["accounts"][0]["rumPageloadEventsAdaptiveGroups"]
    return {date.fromisoformat(g["dimensions"]["date"]): (g["sum"]["visits"], g["count"]) for g in groups}


def sync(db: Session, client: httpx.Client, account: str, monitor: Monitor, today: date) -> None:
    """Refresh the last week, or the whole history the first time. Caller commits."""
    known = db.scalar(select(func.min(DailyVisits.day)).where(DailyVisits.monitor_id == monitor.id))
    oldest_wanted = today - timedelta(days=(CHUNK_DAYS if known else HISTORY_DAYS) - 1)
    found: dict[date, tuple[int, int]] = {}
    end = covered_from = today
    while end >= oldest_wanted:
        covered_from = max(oldest_wanted, end - timedelta(days=CHUNK_DAYS - 1))
        found |= fetch(client, account, site_tag(monitor), covered_from, end)
        end = covered_from - timedelta(days=1)

    first = min([d for d in (known, *found) if d], default=None)
    if first is None:
        return
    # Cloudflare omits quiet days. After counting began, a missing day really is zero.
    day = max(first, covered_from)
    while day <= today:
        visits, views = found.get(day, (0, 0))
        db.merge(DailyVisits(monitor_id=monitor.id, day=day, visits=visits, views=views))
        day += timedelta(days=1)


@job(every_s=3600)
def sync_job(db: Session) -> None:
    account, token = os.getenv("CLOUDFLARE_ACCOUNT_ID"), os.getenv("CLOUDFLARE_API_TOKEN")
    if not account or not token:
        return
    with httpx.Client(headers={"Authorization": f"Bearer {token}"}, timeout=10) as client:
        for monitor in db.scalars(select(Monitor).where(Monitor.enabled.is_(True))).all():
            if site_tag(monitor) is None:
                continue
            try:
                sync(db, client, account, monitor, utcnow().date())
                db.commit()
            except Exception as e:
                db.rollback()
                log.warning("visits for %s not updated: %s", monitor.name, e)
                return  # the worker also runs the checks, so never wait on a failing API twice
