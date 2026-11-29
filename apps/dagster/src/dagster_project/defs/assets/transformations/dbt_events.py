from collections.abc import Iterator, Mapping
from typing import Any

from dagster import AssetExecutionContext, AssetKey, AutomationCondition
from dagster_dbt import DagsterDbtTranslator, DbtCliResource, dbt_assets

from dagster_project.dbt_config import dbt_project

GROUP = "dbt_events"
# dagster.yaml `concurrency.pools.default_limit: 1` serializes builds in this
# pool, so overlapping ingestion completions cannot run dbt concurrently.
POOL = "dbt"


class EventsDbtTranslator(DagsterDbtTranslator):
    def get_asset_key(self, dbt_resource_props: Mapping[str, Any]) -> AssetKey:
        # dbt sources (`bronze.events_nba`, ...) are the landing tables written
        # by the ingestion assets; reuse those keys so lineage connects.
        if dbt_resource_props["resource_type"] == "source":
            return AssetKey(dbt_resource_props["name"])
        return super().get_asset_key(dbt_resource_props)

    def get_group_name(self, dbt_resource_props: Mapping[str, Any]) -> str | None:
        return GROUP

    def get_automation_condition(
        self, dbt_resource_props: Mapping[str, Any]
    ) -> AutomationCondition | None:
        # Rebuild after any upstream ingestion lands. Drop the missing-deps
        # guard: a source that has never materialized (e.g. calendar OAuth not
        # set up yet) must not block the other sources from reaching gold.
        return AutomationCondition.eager().without(
            ~AutomationCondition.any_deps_missing()
        )


if dbt_project is not None:

    @dbt_assets(
        manifest=dbt_project.manifest_path,
        project=dbt_project,
        dagster_dbt_translator=EventsDbtTranslator(),
        pool=POOL,
    )
    def dbt_events(context: AssetExecutionContext, dbt: DbtCliResource) -> Iterator:
        """Build and test the silver/gold event models from the landing tables."""
        yield from dbt.cli(["build"], context=context).stream()
