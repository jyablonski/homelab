/* All-day calendar events must span local calendar days, not UTC ones. */
select event_id
from {{ ref('fct_events') }}
where
    is_all_day
    and (
        (starts_at at time zone '{{ var("agenda_timezone") }}')::time <> '00:00'
        or ends_at is null
        or (ends_at at time zone '{{ var("agenda_timezone") }}')::time <> '00:00'
    )
