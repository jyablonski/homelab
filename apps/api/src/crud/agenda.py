import logging
from datetime import date, datetime, timedelta
from zoneinfo import ZoneInfo

from psycopg2 import errorcodes
from sqlalchemy import Select, and_, func, or_, select
from sqlalchemy.exc import ProgrammingError
from sqlalchemy.orm import Session

from api_models.agenda import (
    AgendaEvent,
    AgendaFreshness,
    AgendaReminder,
    AgendaReminderGroups,
    AgendaTodayResponse,
    AgendaWindow,
    EventsUpcomingResponse,
)
from database_models.events import events_obt
from database_models.reminder import ReminderRow

AGENDA_TIMEZONE = "America/Los_Angeles"
DEFAULT_DUE_SOON_DAYS = 7
DEFAULT_EVENT_HOURS = 24
LA_TZ = ZoneInfo(AGENDA_TIMEZONE)
# Every source ingests on a daily Dagster schedule; allowing twice that
# tolerates one missed run before the agenda flags the source as stale.
EVENT_SOURCE_MAX_AGE = {
    "nba": timedelta(hours=48),
    "cs2": timedelta(hours=48),
    "ufc": timedelta(hours=48),
    "google_calendar": timedelta(hours=48),
}

MISSING_GOLD_PGCODES = {errorcodes.UNDEFINED_TABLE, errorcodes.UNDEFINED_COLUMN}

logger = logging.getLogger(__name__)


def get_today_agenda(
    *,
    session: Session,
    hours: int = DEFAULT_EVENT_HOURS,
    due_soon_days: int = DEFAULT_DUE_SOON_DAYS,
    now: datetime | None = None,
) -> AgendaTodayResponse:
    generated_at = _local_now(now)
    today = generated_at.date()
    window = _window(generated_at, hours=hours, due_soon_days=due_soon_days)
    reminders = _reminder_groups(
        session=session,
        today=today,
        due_soon_days=due_soon_days,
    )
    events, freshness = _event_data(
        session=session, window=window, generated_at=generated_at
    )
    return AgendaTodayResponse(
        generated_at=generated_at,
        timezone=AGENDA_TIMEZONE,
        window=window,
        reminders=reminders,
        events=events,
        freshness=freshness,
    )


def get_upcoming_events(
    *,
    session: Session,
    hours: int = DEFAULT_EVENT_HOURS,
    due_soon_days: int = DEFAULT_DUE_SOON_DAYS,
    now: datetime | None = None,
) -> EventsUpcomingResponse:
    generated_at = _local_now(now)
    window = _window(generated_at, hours=hours, due_soon_days=due_soon_days)
    events, freshness = _event_data(
        session=session, window=window, generated_at=generated_at
    )
    return EventsUpcomingResponse(
        generated_at=generated_at,
        timezone=AGENDA_TIMEZONE,
        window=window,
        events=events,
        freshness=freshness,
    )


def _reminder_groups(
    *,
    session: Session,
    today: date,
    due_soon_days: int,
) -> AgendaReminderGroups:
    due_soon_end = today + timedelta(days=due_soon_days)

    active_statement = (
        select(ReminderRow)
        .where(ReminderRow.is_completed.is_(False))
        .where(ReminderRow.reminder_start_date <= today)
        .where(
            (ReminderRow.reminder_end_date.is_(None))
            | (ReminderRow.reminder_end_date >= today)
        )
        .order_by(ReminderRow.reminder_start_date.asc(), ReminderRow.id.asc())
    )
    due_soon_statement = (
        select(ReminderRow)
        .where(ReminderRow.is_completed.is_(False))
        .where(ReminderRow.reminder_start_date > today)
        .where(ReminderRow.reminder_start_date <= due_soon_end)
        .order_by(ReminderRow.reminder_start_date.asc(), ReminderRow.id.asc())
    )
    completed_statement = (
        select(ReminderRow)
        .where(ReminderRow.is_completed.is_(True))
        .order_by(ReminderRow.completed_at.desc(), ReminderRow.id.asc())
        .limit(25)
    )

    return AgendaReminderGroups(
        active=_serialize_reminders(session, active_statement),
        due_soon=_serialize_reminders(session, due_soon_statement),
        completed=_serialize_reminders(session, completed_statement),
    )


def _serialize_reminders(
    session: Session,
    statement: Select[tuple[ReminderRow]],
) -> list[AgendaReminder]:
    return [_agenda_reminder(row) for row in session.scalars(statement).all()]


def _agenda_reminder(row: ReminderRow) -> AgendaReminder:
    return AgendaReminder(
        id=row.id,
        type=row.reminder_type,
        message=row.reminder_message,
        start_date=row.reminder_start_date,
        end_date=row.reminder_end_date,
        is_completed=row.is_completed,
    )


def _window(
    generated_at: datetime,
    *,
    hours: int,
    due_soon_days: int,
) -> AgendaWindow:
    return AgendaWindow(
        start=generated_at,
        end=generated_at + timedelta(hours=hours),
        due_soon_days=due_soon_days,
    )


def _event_data(
    *,
    session: Session,
    window: AgendaWindow,
    generated_at: datetime,
) -> tuple[list[AgendaEvent], list[AgendaFreshness]]:
    try:
        return (
            _events(session=session, window=window),
            _freshness(session=session, generated_at=generated_at),
        )
    except ProgrammingError as exc:
        # Before the first dbt build (fresh cluster) gold.events_obt is missing,
        # or it predates a column this query needs. Degrade to "no events"
        # rather than failing the whole agenda, including reminders.
        if getattr(exc.orig, "pgcode", None) not in MISSING_GOLD_PGCODES:
            raise
        session.rollback()
        logger.warning(
            "gold events unavailable",
            extra={"error_type": type(exc.orig).__name__},
        )
        return [], [
            AgendaFreshness(
                source=source,
                last_success_at=None,
                status="fetch_failed",
                message=(
                    "gold.events_obt is missing or out of date; run the dbt_events job."
                ),
            )
            for source in EVENT_SOURCE_MAX_AGE
        ]


def _events(*, session: Session, window: AgendaWindow) -> list[AgendaEvent]:
    columns = events_obt.c
    statement = (
        select(events_obt)
        .where(columns.start_at <= window.end)
        # end_at is exclusive and only set for sources with durations
        # (calendar); point-in-time sports events must start inside the window.
        .where(
            or_(
                columns.end_at > window.start,
                and_(columns.end_at.is_(None), columns.start_at >= window.start),
            )
        )
        .order_by(columns.start_at.asc(), columns.id.asc())
    )
    return [
        AgendaEvent(
            id=row["id"],
            source=row["source"],
            category=row["category"],
            league=row["league"],
            title=row["title"],
            start_at=row["start_at"].astimezone(LA_TZ),
            status=row["status"],
            metadata=row["metadata"],
        )
        for row in session.execute(statement).mappings()
    ]


def _freshness(*, session: Session, generated_at: datetime) -> list[AgendaFreshness]:
    statement = select(
        events_obt.c.source,
        func.max(events_obt.c.source_modified_at),
    ).group_by(events_obt.c.source)
    last_success_by_source = dict(session.execute(statement).tuples().all())
    return [
        _source_freshness(
            source=source,
            last_success_at=last_success_by_source.get(source),
            max_age=max_age,
            generated_at=generated_at,
        )
        for source, max_age in EVENT_SOURCE_MAX_AGE.items()
    ]


def _source_freshness(
    *,
    source: str,
    last_success_at: datetime | None,
    max_age: timedelta,
    generated_at: datetime,
) -> AgendaFreshness:
    if last_success_at is None:
        return AgendaFreshness(
            source=source,
            last_success_at=None,
            status="fetch_failed",
            message="No rows in gold.events_obt for this source.",
        )

    last_success_at = last_success_at.astimezone(LA_TZ)
    if generated_at - last_success_at > max_age:
        return AgendaFreshness(
            source=source,
            last_success_at=last_success_at,
            status="stale",
            message=f"No update in over {max_age.total_seconds() / 3600:.0f} hours.",
        )
    return AgendaFreshness(
        source=source,
        last_success_at=last_success_at,
        status="fresh",
        message=None,
    )


def _local_now(now: datetime | None) -> datetime:
    if now is None:
        return datetime.now(LA_TZ)
    if now.tzinfo is None:
        return now.replace(tzinfo=LA_TZ)
    return now.astimezone(LA_TZ)
