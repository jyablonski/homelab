TRUNCATE
    source.events_nba,
    source.events_cs,
    source.events_ufc,
    source.events_ufc_fighters,
    source.events_google_calendar
RESTART IDENTITY CASCADE;

INSERT INTO source.events_nba (
    source_event_id,
    league,
    event_name,
    event_start,
    status,
    home_team,
    away_team,
    venue,
    source,
    modified_at
)
VALUES
    (
        'nba-scheduled',
        'NBA',
        'Los Angeles Lakers at Golden State Warriors',
        current_timestamp + interval '3 hours',
        '7:00 PM ET',
        'Golden State Warriors',
        'Los Angeles Lakers',
        'Chase Center',
        'nba',
        current_timestamp
    ),
    (
        'nba-completed',
        'NBA',
        'Boston Celtics at New York Knicks',
        current_timestamp - interval '3 hours',
        'Final',
        'New York Knicks',
        'Boston Celtics',
        'Madison Square Garden',
        'nba',
        current_timestamp
    );

INSERT INTO source.events_cs (
    source_event_id,
    league,
    event_name,
    event_start,
    status,
    team1,
    team2,
    tournament,
    maps,
    rating,
    source,
    modified_at
)
VALUES (
    'cs-live',
    'CS2',
    'Team Spirit vs Vitality',
    current_timestamp,
    'live',
    'Team Spirit',
    'Vitality',
    'IEM',
    'bo3',
    5,
    'hltv',
    current_timestamp
);

INSERT INTO source.events_ufc (
    source_event_id,
    league,
    event_name,
    event_start,
    location,
    source_url,
    source,
    modified_at
)
VALUES (
    'ufc-scheduled',
    'UFC',
    'UFC Fight Night',
    current_timestamp + interval '8 hours',
    'Las Vegas, NV',
    'https://example.test/ufc-scheduled',
    'espn',
    current_timestamp
);

INSERT INTO source.events_ufc_fighters (
    source_event_id,
    fighter_id,
    fighter_name,
    bout_id,
    corner,
    outcome,
    source,
    modified_at
)
VALUES
    (
        'ufc-scheduled',
        'fighter-red',
        'Red Corner',
        'bout-main',
        'red',
        NULL,
        'espn',
        current_timestamp
    ),
    (
        'ufc-scheduled',
        'fighter-blue',
        'Blue Corner',
        'bout-main',
        'blue',
        NULL,
        'espn',
        current_timestamp
    );

-- One timed event, one all-day event (stored as UTC midnight like ingestion
-- does), and one soft-deleted row that must not reach silver.
INSERT INTO source.events_google_calendar (
    account_email,
    calendar_id,
    calendar_summary,
    source_event_id,
    source_instance_id,
    event_name,
    event_start,
    event_end,
    is_all_day,
    status,
    transparency,
    visibility,
    location,
    html_link,
    raw,
    source,
    last_seen_at,
    modified_at
)
VALUES
    (
        'person@example.test',
        'primary',
        'Personal',
        'cal-timed',
        'cal-timed',
        'Dentist',
        current_timestamp + interval '2 hours',
        current_timestamp + interval '3 hours',
        false,
        'confirmed',
        'opaque',
        'default',
        'Main St Clinic',
        'https://calendar.example.test/cal-timed',
        '{}',
        'google_calendar',
        current_timestamp,
        current_timestamp
    ),
    (
        'person@example.test',
        'primary',
        'Personal',
        'cal-all-day',
        'cal-all-day',
        'Holiday',
        current_date::timestamp AT TIME ZONE 'UTC',
        (current_date + 1)::timestamp AT TIME ZONE 'UTC',
        true,
        'confirmed',
        'transparent',
        'default',
        NULL,
        NULL,
        '{}',
        'google_calendar',
        current_timestamp,
        current_timestamp
    ),
    (
        'person@example.test',
        'primary',
        'Personal',
        'cal-cancelled',
        'cal-cancelled',
        'Removed meeting',
        current_timestamp + interval '4 hours',
        current_timestamp + interval '5 hours',
        false,
        'cancelled',
        'opaque',
        'default',
        NULL,
        NULL,
        '{}',
        'google_calendar',
        current_timestamp,
        current_timestamp
    );
