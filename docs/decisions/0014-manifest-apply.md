# Manifest apply is a bound root approval

**Status:** accepted

## Context

A laptop `weborc apply` creates serving paths and SQLite, and asks root before it attaches Valkey, adds cron, or generates a secret. GitHub Actions deploy code only. A deploy token cannot create a site. The server admin CLI remains `wbr`.

## Decision

1. One plan function serves `weborc apply --dry-run` and the real apply. The plan hash is sha256 of canonical JSON for the manifest plus route names and paths, database ids, cache engine, and cron names. No timestamps.
2. The privileged half is one `ApplyManifest` approval. It expires in 15 minutes. Other approvals keep the 5-minute default. The same hash reuses the open request.
3. `sudo wbr approve` prints the plain plan and asks on a terminal. There is no `--yes`. The agent never runs it.
4. Creating SQLite is direct. It is a file in the site directory, with no package and no password. Removing it, or removing Valkey or cron, requires `weborc apply --prune` and an approval, and does not delete the data.
5. Postgres and MariaDB may be declared in `webor.yaml`. The engine package is installed by the operator first. Creating the database is part of the same `ApplyManifest` approval. The apply path then binds a one-shot `EnsureSiteDatabase` approval to that already-approved plan.
6. CI that still needs a privileged resource exits 13 immediately.
7. Binary routes, jobs, and optional cron schedules are in the manifest. `weborc apply` builds or uploads those artifacts. Starting a new job and running a one-shot cron stay panel actions.

## Consequences

- Exit codes: 2 invalid manifest, 3 not logged in, 4 container runtime missing, 10 expired, 11 denied, 12 plan changed, 13 pending.
- The audit log records the request, the plan hash, and the approving uid.
