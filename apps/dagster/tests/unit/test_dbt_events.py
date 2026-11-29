from __future__ import annotations
import pytest
from dagster import AssetKey, AutomationConditionSensorDefinition

from dagster_project.dbt_config import dbt_project
from dagster_project.definitions import build_definitions
from dagster_project.defs.assets.transformations.dbt_events import (
    GROUP,
    POOL,
    EventsDbtTranslator,
)

pytestmark = pytest.mark.unit

INGESTION_KEYS = {
    AssetKey("events_nba"),
    AssetKey("events_cs"),
    AssetKey("events_ufc"),
    AssetKey("events_ufc_fighters"),
    AssetKey("events_google_calendar"),
}

# CI runs `dbt parse` on apps/dbt before pytest (see .github/workflows/dagster.yaml);
# locally, run it once to exercise these tests.
requires_manifest = pytest.mark.skipif(
    dbt_project is None, reason="apps/dbt manifest missing; run `dbt parse` first"
)


def test_translator_maps_sources_to_ingestion_keys():
    translator = EventsDbtTranslator()
    source_props = {
        "resource_type": "source",
        "source_name": "bronze",
        "name": "events_nba",
    }
    assert translator.get_asset_key(source_props) == AssetKey("events_nba")
    assert translator.get_group_name(source_props) == GROUP
    assert translator.get_automation_condition(source_props) is not None


@requires_manifest
def test_dbt_assets_connect_to_ingestion_assets():
    definitions = build_definitions(with_examples=False)
    graph = definitions.resolve_asset_graph()

    events_obt = AssetKey(["gold", "events_obt"])
    assert events_obt in graph.get_all_asset_keys()
    assert graph.get(events_obt).group_name == GROUP

    # Every dbt source dependency resolves to a real ingestion asset rather
    # than a dangling `bronze/*` external key.
    fct_events_deps = graph.get(AssetKey(["silver", "fct_events"])).parent_keys
    assert fct_events_deps == INGESTION_KEYS - {AssetKey("events_ufc_fighters")}
    assert not any(key.path[0] == "bronze" for key in graph.get_all_asset_keys())


@requires_manifest
def test_dbt_assets_use_single_slot_pool_and_automation():
    definitions = build_definitions(with_examples=False)
    graph = definitions.resolve_asset_graph()
    node = graph.get(AssetKey(["gold", "events_obt"]))

    assert node.automation_condition is not None
    assert POOL in (node.pools or set())
    assert "dbt" in (definitions.resources or {})
    assert any(
        isinstance(sensor, AutomationConditionSensorDefinition)
        and sensor.name == "dbt_events_automation_sensor"
        for sensor in definitions.sensors or []
    )
    assert any(
        schedule.name == "dbt_events_schedule"
        for schedule in definitions.schedules or []
    )
