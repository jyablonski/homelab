from __future__ import annotations
from dagster import (
    AssetSelection,
    AutomationConditionSensorDefinition,
    DefaultSensorStatus,
)

from dagster_project.dbt_config import dbt_project
from dagster_project.defs.assets.transformations.dbt_events import GROUP

if dbt_project is not None:
    # Evaluates the eager automation conditions on the dbt assets. Running by
    # default so gold refreshes after ingestion without a manual UI toggle.
    dbt_events_automation_sensor = AutomationConditionSensorDefinition(
        "dbt_events_automation_sensor",
        target=AssetSelection.groups(GROUP),
        default_status=DefaultSensorStatus.RUNNING,
    )
