# Homelab Tools

Standalone Go application for reusable homelab utilities. The first package is a destination-agnostic backup toolkit; future operational tools can add packages under `pkg/` and commands under `cmd/`. The application can later run as a Kubernetes jobs-only release.

## Backup toolkit

The `pkg/backup` package provides:

- atomic filesystem artifact writes
- SHA-256 and size metadata
- JSON manifests
- injectable command execution for testing
- PostgreSQL logical backups using `pg_dump` and `pg_dumpall`
- generic file-artifact backups for application-generated archives
- a filesystem store and an S3-compatible store (Backblaze B2 in production) that streams artifacts without local disk and aborts the upload if the producer fails

The manifest is written last, so a run is complete only when its `manifest.json` exists. Architecture, B2 setup, and restore steps live in [notes/services/backups.md](../../notes/services/backups.md).

The CLI emits JSON-structured lifecycle logs to stderr using Go's `log/slog`. Logs include the backup kind, run ID, database names, artifact keys, sizes, and failure stages; database credentials are not logged.

Run a PostgreSQL backup locally into a directory (use `--destination s3://bucket/prefix` plus `BACKUP_S3_*` env vars for S3):

```bash
cd apps/tools
PGHOST=localhost PGUSER=postgres PGPASSWORD='...' go run ./cmd/homelab-backup postgres --destination ./backups
```

Copy an application-generated archive, such as a Home Assistant backup, into the same artifact and manifest format:

```bash
cd apps/tools
go run ./cmd/homelab-backup file \
  --kind home-assistant \
  --source /config/backups/backup.tar \
  --destination ./backups
```

Longhorn volume backups remain a separate infrastructure concern and should use Longhorn `RecurringJob` resources rather than this module.

## Development

```bash
cd apps/tools
go tool gotestsum --format=short-verbose -- ./...
go vet ./...
go build ./cmd/...
```

The module pins `gotestsum`, `deadcode`, and `golint` as Go tools in `go.mod`. Go formatting, tests, dead-code analysis, and lint checks run through pre-commit and the Go Quality workflow. The workflow requires at least 90% statement coverage for the module's tested packages.

The PostgreSQL integration test uses Testcontainers and runs automatically when Docker is available. It skips locally when Docker is unavailable, but should run in CI where the hosted runner provides Docker.

The `tools` Helmfile release deploys this image as a jobs-only workload chart release. `values.yaml` defines the `postgres-backup` CronJob that writes to B2 (suspended until the Talos cluster; run it on demand from Runner); `secrets.sops.yaml` holds the B2 key and Postgres password.
