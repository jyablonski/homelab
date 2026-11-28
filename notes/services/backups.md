# Backups

Off-cluster backups go to one private Backblaze B2 bucket through its S3-compatible API. Git and Helmfile remain the source of truth for cluster objects; backups only cover state that cannot be rebuilt from the repo.

B2 was chosen while the homelab is still ramping up because the first 10 GB is free indefinitely, paid storage is cheaper than AWS S3, and application keys are scoped directly to a bucket and prefix with no IAM policies. Cloudflare R2 is the alternative to revisit if the public Cloudflare Tunnel split ships. See `notes/plans/2026-11/backups-and-restore.md` for the full trade-off.

## What is backed up

| Data                                                     | Mechanism                                                         | Schedule (UTC)                           | Retention                     | Location in bucket         |
| -------------------------------------------------------- | ----------------------------------------------------------------- | ---------------------------------------- | ----------------------------- | -------------------------- |
| PostgreSQL (globals, `postgres`, `authentik`, `dagster`) | `tools-postgres-backup` CronJob running `homelab-backup postgres` | daily 10:00 (suspended)                  | B2 lifecycle rule on `tools/` | `tools/postgres/<run-id>/` |
| Home Assistant volume                                    | Longhorn `RecurringJob` via the `longhorn-offsite` StorageClass   | daily 11:00, weekly Sun 12:00 (disabled) | 7 daily, 4 weekly             | `longhorn/`                |

Not backed up on purpose: Mosquitto (retained MQTT messages only; devices republish state), Prometheus, Loki, the registry (images are rebuilt by `make up`), and Pi-hole (configuration is in Git). The Postgres volume itself is not Longhorn-backed-up: the logical dump is the trusted, application-consistent restore path, and daily block-level copies of a database volume would eat the free tier.

A Postgres run is complete only if its `manifest.json` exists. The manifest is written last and lists every artifact with its size and SHA-256, so a run that failed partway leaves artifacts without a manifest.

## Components

- `apps/tools`: Go `homelab-backup` CLI. `--destination s3://bucket/prefix` streams `pg_dump` output straight to B2 with no PVC; a failed dump aborts the multipart upload instead of committing a truncated object. S3 settings come from `BACKUP_S3_*` env vars.
- `apps/tools/values.yaml` and the `tools` Helmfile release: jobs-only workload chart release with the nightly CronJob. It is labeled runnable, so the Runner UI can trigger an on-demand backup.
- `services/longhorn/values.yaml`: `defaultBackupStore` points Longhorn at `s3://<bucket>@<region>/longhorn/`.
- `services/longhorn/chart` (`longhorn-backups` release): backup target credential Secret, the `longhorn-offsite` StorageClass, and the `RecurringJob`s. Any PVC using `longhorn-offsite` joins the `offsite` recurring job group automatically.
- `services/prometheus/values.yaml`: `BackupJobFailed`, `PostgresBackupStale`, and `LonghornBackupFailed` alerts.

The bucket name and region appear in three places that must stay in sync: `services/longhorn/values.yaml` (`backupTarget`), `services/longhorn/chart/values.yaml` (`endpoint`), and `apps/tools/values.yaml` (`BACKUP_S3_ENDPOINT`, `BACKUP_S3_REGION`, `--destination`).

## One-time B2 setup

1. Create a B2 account. The region (for example `us-west-004`) is chosen at signup and appears in the S3 endpoint `s3.<region>.backblazeb2.com`.
2. Create a private bucket, default `jyablonski-homelab-backups` (names are global; if taken, update the three places above). Enable default encryption (SSE-B2).
3. Add lifecycle rules (Lifecycle Settings → Use custom lifecycle rules). B2 buckets keep every version: an S3 delete only hides a file, and hidden versions still count toward storage. Without a delete rule, Longhorn's retention would never free space.

   | File name prefix | Days till hide | Days till delete | Effect                                                                    |
   | ---------------- | -------------- | ---------------- | ------------------------------------------------------------------------- |
   | `tools/`         | 30             | 1                | Dumps expire 30 days after upload (the tools key cannot delete).          |
   | `longhorn/`      | (blank)        | 1                | Files Longhorn deletes for retention are permanently removed a day later. |

   B2 cancels abandoned multipart uploads only through the API lifecycle field `daysFromStartingToCancelingUnfinishedLargeFiles`; the tool already aborts failed uploads, so this is optional.

4. Under Caps & Alerts, set $0 caps (the free tier: 10 GB storage, 1 GB/day download, 2,500/day Class B and Class C transactions) and enable the email alerts. A cap makes B2 reject requests rather than bill: a full bucket surfaces as `BackupJobFailed`, and a restore larger than 1 GB needs the download cap raised temporarily. Longhorn's backup target poll is set to hourly (`pollInterval` in `services/longhorn/values.yaml`) so its list and read calls stay well under the transaction caps.
5. Create two application keys under Application Keys → Add a New Application Key (never use the master key in the cluster). Restrict each to the bucket, leave "Allow List All Bucket Names" unchecked, and leave Duration blank:

   | Key name           | File name prefix | Type of Access | Why                                                                                   |
   | ------------------ | ---------------- | -------------- | ------------------------------------------------------------------------------------- |
   | `homelab-tools`    | `tools/`         | Write Only     | Uploads only; a compromised workload cannot read or delete dump history.              |
   | `homelab-longhorn` | `longhorn/`      | Read and Write | Longhorn lists, reads, and deletes its own backups to enforce retention and restores. |

   B2 shows each key's applicationKey only once. If the first manual backup fails with `AccessDenied`, recreate `homelab-tools` as Read and Write. Restores need read access: create a temporary Read Only key for `tools/` and delete it afterwards.

6. Put the keys into SOPS. Each file was created with `replace-me` placeholders:

   ```bash
   sops apps/tools/secrets.sops.yaml          # env.BACKUP_S3_ACCESS_KEY_ID / env.BACKUP_S3_SECRET_ACCESS_KEY <- homelab-tools keyID / applicationKey
   sops services/longhorn/secrets.sops.yaml   # backupTarget.accessKeyId / backupTarget.secretAccessKey <- homelab-longhorn keyID / applicationKey
   ```

   `apps/tools/secrets.sops.yaml` also holds `env.PGPASSWORD`, copied from the Postgres superuser password in `services/postgres/secrets.sops.yaml`; update both if that password rotates.

7. `make sync`, then confirm: the Longhorn UI (Settings → Backup Target) shows the default target as available, and a manual run (below) uploads a run folder with a manifest.

## Operations

Schedules are off while the cluster runs on the desktop, which is usually off overnight: the CronJob is `suspend: true` and both Longhorn `RecurringJob`s are `enabled: false`. Take backups on demand (below), and before any `make down`. `PostgresBackupStale` only evaluates while the CronJob is unsuspended. Re-enable both after the Talos migration (`TODO(talos)` in `apps/tools/values.yaml` and `services/longhorn/chart/values.yaml`).

Trigger a Postgres backup now, from the Runner UI or:

```bash
kubectl -n apps create job --from=cronjob/tools-postgres-backup tools-postgres-backup-manual-$(date +%s)
kubectl -n apps logs -f job/<job-name>
```

Trigger a Longhorn backup now: Longhorn UI → Volume → select volume → Create Backup.

The image is rebuilt and pushed like any app: `make image-build-push SERVICE=tools`. Under `make dev`, Tilt rebuilds it on source changes; the next Job run picks it up.

## Restore PostgreSQL

Tested end to end against Postgres 17 containers with these commands. The dump is custom-format and restored per database; globals restore roles first.

1. Download the latest complete run (one with `manifest.json`) using any S3 client and a key that can read `tools/`:

   ```bash
   export AWS_ACCESS_KEY_ID=<keyID> AWS_SECRET_ACCESS_KEY=<applicationKey>
   ENDPOINT=https://s3.us-west-004.backblazeb2.com
   aws s3 ls --endpoint-url "$ENDPOINT" s3://jyablonski-homelab-backups/tools/postgres/
   aws s3 cp --recursive --endpoint-url "$ENDPOINT" s3://jyablonski-homelab-backups/tools/postgres/<run-id>/ ./restore/
   ```

2. Verify checksums against the manifest:

   ```bash
   cd restore && jq -r '.artifacts[] | "\(.sha256)  \(.key | split("/") | last)"' manifest.json | sha256sum -c
   ```

3. Stop writers so `--clean` is not blocked by open connections: scale `apps` workloads, the Dagster releases, and Authentik to zero (or restore right after a cold `make up` before using anything).

4. Restore through the Postgres LoadBalancer (`192.168.76.243`) with a matching v17 client, for example from a container:

   ```bash
   docker run --rm -it --network host -v "$PWD":/restore:ro -e PGHOST=192.168.76.243 -e PGUSER=postgres -e PGPASSWORD=<postgres password> postgres:17-alpine sh -c '
     psql -q -f /restore/globals.sql   # "already exists" errors for initdb-created roles are expected
     for db in postgres authentik dagster; do pg_restore --clean --if-exists --dbname "$db" "/restore/$db.dump"; done'
   ```

   On a cold bootstrap the init scripts already created the `authentik` and `dagster` databases; on a hand-built server, `CREATE DATABASE` them first.

5. Scale workloads back up and spot-check: agenda reminders render, Authentik login works, Dagster shows run history.

## Restore a Longhorn volume

Not yet drilled; needs real B2 credentials and a running cluster.

1. Bring up infrastructure (`make up` or `helmfile sync --selector bootstrap=infra`). Longhorn polls the backup target and lists existing backups under Backup.
2. Scale the owning workload to zero and delete its new, empty PVC (`kubectl -n home-automation get pvc`).
3. Longhorn UI → Backup → select the volume → Restore Latest Backup, enable "Use Previous Name".
4. When the restored volume is detached and healthy, Volume → Create PV/PVC with the original namespace and PVC name.
5. Scale the workload back up and confirm Home Assistant configuration and history came back.

## Runbooks

### BackupJobFailed

A `tools-postgres-backup` Job exhausted its retries. Read the Job logs (`kubectl -n apps logs job/<job_name>`); the `stage` field in the JSON error line says where it failed. Common causes: `replace-me` B2 credentials, a revoked or wrong-prefix key (`AccessDenied`), Postgres unreachable, or a `pg_dump` version mismatch after a Postgres major upgrade (update `postgresql17-client` in `apps/tools/Dockerfile`). Fix, then trigger a manual run. Failed Jobs expire after 24 hours, which clears the alert.

### PostgresBackupStale

Only fires while the CronJob is scheduled (not suspended). No successful `tools-postgres-backup` run in 26 hours, or none since the CronJob was created. On desktop K3s this is expected after the workstation was off overnight; trigger a manual run. Otherwise check for a suspended CronJob, `BackupJobFailed`, or the scheduler skipping runs past `startingDeadlineSeconds`.

### LonghornBackupFailed

A Longhorn backup is in the Error state. Check Settings → Backup Target availability first (credentials, endpoint, or bucket name), then the volume's backup error message in the Longhorn UI. Longhorn keeps reporting an errored backup until it is deleted, so delete it in the Longhorn UI once a newer backup succeeds to clear the alert.
