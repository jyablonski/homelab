from sqlalchemy import Column, DateTime, MetaData, Table, Text
from sqlalchemy.dialects.postgresql import JSONB

# dbt owns gold.* (apps/dbt/models/gold). Keep it off Base.metadata so
# create_all/drop_all never touch it; the API only reads these tables.
gold_metadata = MetaData(schema="gold")

events_obt = Table(
    "events_obt",
    gold_metadata,
    Column("id", Text, primary_key=True),
    Column("source", Text, nullable=False),
    Column("category", Text, nullable=False),
    Column("league", Text, nullable=False),
    Column("title", Text, nullable=False),
    Column("start_at", DateTime(timezone=True), nullable=False),
    Column("end_at", DateTime(timezone=True)),
    Column("status", Text, nullable=False),
    Column("metadata", JSONB, nullable=False),
    Column("source_modified_at", DateTime(timezone=True), nullable=False),
)
