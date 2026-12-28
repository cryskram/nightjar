"""Daily uptime totals. They outlive the raw checks, which retention deletes after 30 days."""
from datetime import date, datetime, time, timedelta, timezone

from sqlalchemy import ForeignKey, case, func, select
from sqlalchemy.orm import Mapped, Session, mapped_column

from ..db import Base, utcnow
from ..jobs import job
from ..models import CheckResult


class DailyUptime(Base):
    __tablename__ = "daily_uptime"
    monitor_id: Mapped[int] = mapped_column(ForeignKey("monitors.id", ondelete="CASCADE"), primary_key=True)
    day: Mapped[date] = mapped_column(primary_key=True)
    checks: Mapped[int]
    up: Mapped[int]


def midnight(day: date) -> datetime:
    return datetime.combine(day, time(), timezone.utc)


def count_checks(db: Session, start: datetime, end: datetime) -> dict[int, tuple[int, int]]:
    """{monitor_id: (checks, up)} for start <= ts < end."""
    rows = db.execute(
        select(CheckResult.monitor_id, func.count(), func.sum(case((CheckResult.ok.is_(True), 1), else_=0)))
        .where(CheckResult.ts >= start, CheckResult.ts < end).group_by(CheckResult.monitor_id)
    ).all()
    return {monitor_id: (checks, up) for monitor_id, checks, up in rows}


def rollup(db: Session, now: datetime | None = None) -> None:
    """Refresh today and yesterday, and fill in older days that have no totals yet. Caller commits."""
    today = (now or utcnow()).astimezone(timezone.utc).date()
    oldest = db.scalar(select(func.min(CheckResult.ts)))
    if oldest is None:
        return
    done = set(db.scalars(select(DailyUptime.day).distinct()))
    recent = {today, today - timedelta(days=1)}
    day = oldest.date()
    while day <= today:
        if day in recent or day not in done:
            counts = count_checks(db, midnight(day), midnight(day + timedelta(days=1)))
            for monitor_id, (checks, up) in counts.items():
                row = db.get(DailyUptime, (monitor_id, day))
                if row is None:
                    db.add(DailyUptime(monitor_id=monitor_id, day=day, checks=checks, up=up))
                elif checks >= row.checks:  # fewer means raw checks were already pruned
                    row.checks, row.up = checks, up
        day += timedelta(days=1)
    db.flush()


@job(every_s=300)
def rollup_job(db: Session) -> None:
    rollup(db)
