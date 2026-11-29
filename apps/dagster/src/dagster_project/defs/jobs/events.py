from __future__ import annotations
from dagster import AssetSelection

from dagster_project.dbt_config import dbt_project
from dagster_project.defs.assets.transformations.dbt_events import GROUP as DBT_GROUP
from dagster_project.defs.jobs.utils import Audience, Domain, create_job

daily_events_job, daily_events_schedule = create_job(
    name="daily_events",
    selection=AssetSelection.groups("nba", "cs", "ufc"),
    audience=Audience.INTERNAL,
    domain=Domain.EVENTS,
    pii=False,
    description="Refresh upcoming event landing tables for all configured sources.",
    schedule="0 6 * * *",
    execution_timezone="America/Los_Angeles",
)

# dbt_project is None until the dbt manifest exists (see dbt_config.py).
if dbt_project is not None:
    # Safety net for the eager automation in transformations/dbt_events.py:
    # a full daily rebuild after the 06:00 ingestion schedules.
    dbt_events_job, dbt_events_schedule = create_job(
        name="dbt_events",
        selection=AssetSelection.groups(DBT_GROUP),
        audience=Audience.INTERNAL,
        domain=Domain.EVENTS,
        pii=True,
        description=(
            "Build and test the dbt silver/gold event models, including calendar "
            "events, from the source landing tables."
        ),
        schedule="30 6 * * *",
        execution_timezone="America/Los_Angeles",
    )
