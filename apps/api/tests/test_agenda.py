from datetime import date, datetime, timedelta
from zoneinfo import ZoneInfo

from sqlalchemy import insert

from crud import agenda
from database import get_engine, get_session
from database_models.events import events_obt
from database_models.reminder import ReminderRow

LA_TZ = ZoneInfo("America/Los_Angeles")
NOW = datetime(2026, 7, 3, 9, 0, tzinfo=LA_TZ)


def _event(event_id: str, **overrides):
    row = {
        "id": event_id,
        "source": "nba",
        "category": "sports",
        "league": "NBA",
        "title": f"Event {event_id}",
        "start_at": NOW + timedelta(hours=3),
        "end_at": None,
        "status": "scheduled",
        "metadata": {},
        "source_modified_at": NOW - timedelta(hours=1),
    }
    row.update(overrides)
    return row


def _calendar_event(event_id: str, **overrides):
    return _event(
        event_id,
        source="google_calendar",
        category="calendar",
        league="Calendar",
        **overrides,
    )


def _insert_events(postgres_settings, *rows):
    with get_engine(postgres_settings).begin() as connection:
        connection.execute(insert(events_obt), list(rows))


def test_today_agenda_returns_frontend_contract(
    reminders_table, events_obt_table, postgres_settings
):
    _insert_events(
        postgres_settings,
        _event(
            "nba-1",
            title="Lakers at Warriors",
            metadata={"location": "Chase Center", "participants": [{"name": "GSW"}]},
        ),
    )
    with get_session(postgres_settings) as session:
        session.add(
            ReminderRow(
                reminder_type="car",
                reminder_message="Get oil changed soon",
                reminder_start_date=date(2026, 7, 3),
            )
        )
        session.add(
            ReminderRow(
                reminder_type="house",
                reminder_message="Change water filter",
                reminder_start_date=date(2026, 7, 3),
                is_completed=True,
                completed_at=NOW,
            )
        )
        session.commit()

        payload = agenda.get_today_agenda(session=session, now=NOW)

    serialized = payload.model_dump(mode="json")
    assert serialized["timezone"] == "America/Los_Angeles"
    assert serialized["window"]["due_soon_days"] == 7
    assert serialized["reminders"]["active"][0]["message"] == "Get oil changed soon"
    assert serialized["reminders"]["active"][0]["type"] == "car"
    assert serialized["reminders"]["completed"][0]["message"] == "Change water filter"
    assert serialized["events"] == [
        {
            "id": "nba-1",
            "source": "nba",
            "category": "sports",
            "league": "NBA",
            "title": "Lakers at Warriors",
            "start_at": "2026-07-03T12:00:00-07:00",
            "status": "scheduled",
            "metadata": {
                "location": "Chase Center",
                "participants": [{"name": "GSW"}],
            },
        }
    ]
    assert [entry["source"] for entry in serialized["freshness"]] == [
        "nba",
        "cs2",
        "ufc",
        "google_calendar",
    ]


def test_upcoming_events_filters_window_and_orders_by_start(
    events_obt_table, postgres_settings
):
    _insert_events(
        postgres_settings,
        _event("later", start_at=NOW + timedelta(hours=20)),
        _event("sooner", start_at=NOW + timedelta(hours=1)),
        _event("already-started", start_at=NOW - timedelta(minutes=30)),
        _event("past-window", start_at=NOW + timedelta(hours=25)),
        _calendar_event(
            "ongoing-meeting",
            start_at=NOW - timedelta(minutes=30),
            end_at=NOW + timedelta(minutes=30),
        ),
        _calendar_event(
            "all-day-today",
            start_at=datetime(2026, 7, 3, tzinfo=LA_TZ),
            end_at=datetime(2026, 7, 4, tzinfo=LA_TZ),
            metadata={"all_day": True},
        ),
        _calendar_event(
            "ended-meeting",
            start_at=NOW - timedelta(hours=2),
            end_at=NOW,
        ),
    )

    with get_session(postgres_settings) as session:
        response = agenda.get_upcoming_events(session=session, hours=24, now=NOW)

    assert response.window.start.isoformat() == "2026-07-03T09:00:00-07:00"
    assert response.window.end.isoformat() == "2026-07-04T09:00:00-07:00"
    assert [event.id for event in response.events] == [
        "all-day-today",
        "ongoing-meeting",
        "sooner",
        "later",
    ]
    assert response.events[0].metadata == {"all_day": True}
    assert response.events[0].start_at.isoformat() == "2026-07-03T00:00:00-07:00"


def test_upcoming_events_reports_per_source_freshness(
    events_obt_table, postgres_settings
):
    _insert_events(
        postgres_settings,
        _event("nba-fresh", source_modified_at=NOW - timedelta(hours=47)),
        _event("nba-older", source_modified_at=NOW - timedelta(days=5)),
        _event("cs2-stale", source="cs2", source_modified_at=NOW - timedelta(hours=49)),
        _event("ufc-fresh", source="ufc", source_modified_at=NOW),
    )

    with get_session(postgres_settings) as session:
        response = agenda.get_upcoming_events(session=session, now=NOW)

    freshness = {entry.source: entry for entry in response.freshness}
    assert freshness["nba"].status == "fresh"
    assert freshness["nba"].last_success_at == NOW - timedelta(hours=47)
    assert freshness["nba"].message is None
    assert freshness["cs2"].status == "stale"
    assert freshness["cs2"].message == "No update in over 48 hours."
    assert freshness["ufc"].status == "fresh"
    assert freshness["google_calendar"].status == "fetch_failed"
    assert freshness["google_calendar"].last_success_at is None


def test_today_agenda_degrades_when_gold_table_missing(
    reminders_table, no_events_obt_table, postgres_settings
):
    with get_session(postgres_settings) as session:
        session.add(
            ReminderRow(
                reminder_type="car",
                reminder_message="Oil change",
                reminder_start_date=date(2026, 7, 3),
            )
        )
        session.commit()

        payload = agenda.get_today_agenda(session=session, now=NOW)

    assert [reminder.message for reminder in payload.reminders.active] == ["Oil change"]
    assert payload.events == []
    assert {entry.status for entry in payload.freshness} == {"fetch_failed"}


def test_upcoming_events_endpoint_serves_gold_rows(
    events_obt_table, postgres_settings, db_test_client
):
    _insert_events(
        postgres_settings,
        _event("soon", start_at=datetime.now(LA_TZ) + timedelta(hours=1)),
    )

    response = db_test_client.get("/v1/events/upcoming", params={"hours": 2})

    assert response.status_code == 200
    assert [event["id"] for event in response.json()["events"]] == ["soon"]


def test_today_agenda_groups_active_and_due_soon_without_duplicates(
    reminders_table,
    events_obt_table,
    postgres_settings,
):
    with get_session(postgres_settings) as session:
        session.add(
            ReminderRow(
                reminder_type="car",
                reminder_message="Oil change",
                reminder_start_date=date(2026, 7, 3),
            )
        )
        session.add(
            ReminderRow(
                reminder_type="house",
                reminder_message="Filter change",
                reminder_start_date=date(2026, 7, 8),
            )
        )
        session.add(
            ReminderRow(
                reminder_type="house",
                reminder_message="Too far away",
                reminder_start_date=date(2026, 7, 20),
            )
        )
        session.commit()

        payload = agenda.get_today_agenda(session=session, now=NOW)

    assert [reminder.message for reminder in payload.reminders.active] == ["Oil change"]
    assert [reminder.message for reminder in payload.reminders.due_soon] == [
        "Filter change"
    ]
