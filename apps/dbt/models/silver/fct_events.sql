with nba as (
    select
        {{ event_key("'nba'", 'source_event_id') }} as event_id,
        {{ event_source_key("'nba'") }} as event_source_id,
        'nba'::text as event_source,
        source_event_id::text as source_event_id,
        trim(event_name)::text as event_title,
        event_start::timestamptz as starts_at,
        null::timestamptz as ends_at,
        false as is_all_day,
        {{ normalize_event_status(
            'status', live_pattern='live|progress|quarter|half'
        ) }}::text as event_status,
        nullif(trim(venue), '')::text as location_name,
        null::text as source_url,
        null::text as competition_name,
        null::text as maps,
        null::integer as rating,
        null::text as calendar_name,
        source::text as upstream_source,
        created_at::timestamptz as source_created_at,
        modified_at::timestamptz as source_modified_at
    from {{ source('bronze', 'events_nba') }}
),

cs2 as (
    select
        {{ event_key("'cs2'", 'source_event_id') }} as event_id,
        {{ event_source_key("'cs2'") }} as event_source_id,
        'cs2'::text as event_source,
        source_event_id::text as source_event_id,
        trim(event_name)::text as event_title,
        event_start::timestamptz as starts_at,
        null::timestamptz as ends_at,
        false as is_all_day,
        {{ normalize_event_status('status') }}::text as event_status,
        null::text as location_name,
        null::text as source_url,
        nullif(trim(tournament), '')::text as competition_name,
        nullif(trim(maps), '')::text as maps,
        rating::integer as rating,
        null::text as calendar_name,
        source::text as upstream_source,
        created_at::timestamptz as source_created_at,
        modified_at::timestamptz as source_modified_at
    from {{ source('bronze', 'events_cs') }}
),

ufc as (
    select
        {{ event_key("'ufc'", 'source_event_id') }} as event_id,
        {{ event_source_key("'ufc'") }} as event_source_id,
        'ufc'::text as event_source,
        source_event_id::text as source_event_id,
        trim(event_name)::text as event_title,
        event_start::timestamptz as starts_at,
        null::timestamptz as ends_at,
        false as is_all_day,
        'scheduled'::text as event_status,
        nullif(trim(location), '')::text as location_name,
        nullif(trim(source_url), '')::text as source_url,
        null::text as competition_name,
        null::text as maps,
        null::integer as rating,
        null::text as calendar_name,
        source::text as upstream_source,
        created_at::timestamptz as source_created_at,
        modified_at::timestamptz as source_modified_at
    from {{ source('bronze', 'events_ufc') }}
),

google_calendar as (
    select
        {{ event_key(
            "'google_calendar'",
            "concat_ws(':', account_email, calendar_id, source_instance_id)"
        ) }} as event_id,
        {{ event_source_key("'google_calendar'") }} as event_source_id,
        'google_calendar'::text as event_source,
        source_instance_id::text as source_event_id,
        trim(event_name)::text as event_title,
        -- Ingestion stores date-only events as UTC midnight of the date; anchor
        -- them to local midnight so "today" means the local calendar day.
        case
            when is_all_day
                then
                    (event_start at time zone 'UTC')::date::timestamp
                    at time zone '{{ var("agenda_timezone") }}'
            else event_start::timestamptz
        end as starts_at,
        case
            when is_all_day
                then
                    (event_end at time zone 'UTC')::date::timestamp
                    at time zone '{{ var("agenda_timezone") }}'
            else event_end::timestamptz
        end as ends_at,
        is_all_day,
        {{ normalize_event_status('status') }}::text as event_status,
        nullif(trim(location), '')::text as location_name,
        nullif(trim(html_link), '')::text as source_url,
        null::text as competition_name,
        null::text as maps,
        null::integer as rating,
        nullif(trim(calendar_summary), '')::text as calendar_name,
        source::text as upstream_source,
        created_at::timestamptz as source_created_at,
        modified_at::timestamptz as source_modified_at
    from {{ source('bronze', 'events_google_calendar') }}
    -- Ingestion soft-deletes events missing from the latest pull by marking
    -- them cancelled, so cancelled rows are not real agenda entries.
    where status <> 'cancelled'
),

all_events as (
    select * from nba
    union all
    select * from cs2
    union all
    select * from ufc
    union all
    select * from google_calendar
),

deduplicated as (
    select
        *,
        {{ latest_row_number('event_id') }} as row_number
    from all_events
)

select
    event_id,
    event_source_id,
    event_source,
    source_event_id,
    event_title,
    starts_at,
    ends_at,
    is_all_day,
    event_status,
    location_name,
    source_url,
    competition_name,
    maps,
    rating,
    calendar_name,
    upstream_source,
    source_created_at,
    source_modified_at,
    current_timestamp as __dbt_generated_at
from deduplicated
where row_number = 1
