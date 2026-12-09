# Telegram Group Manager V1

A modular Go application with PostgreSQL as durable authority, one shared Redis deployment for runtime state, and immutable in-process policies for message checking. All work and quality gates run locally; no GitHub integration or remote CI is required.

The five primary specifications define the product. Saved tasks are indexed in `.engineering/TASKS.md`; `.engineering/state.json` records actual completion and test evidence. This README describes running the implementation; it does not assert that every release gate has passed.

## Local development deployment

Requirements: Linux AMD64, Docker with Compose v2, Go 1.26 for host development, Python 3 for secret/bootstrap and validation scripts. The supplied Dockerization skill fixes the production target at `linux/amd64`, `GOAMD64=v1`. The installed host compiler is Go 1.26.0; the pinned Docker builder is Go 1.26.11. Docker runs the actual target natively on the inspected x86-64 host.

For an isolated local stack with a deliberately invalid Telegram token:

```sh
cp .env.example .env
python3 scripts/init-secrets.py --development
scripts/deploy.sh
scripts/smoke.sh
```

The init command refuses to overwrite an existing secret directory. To add the encryption key to an existing installation without replacing credentials, run `python3 scripts/init-secrets.py --add-encryption-key` once; an existing key is never overwritten. If `.secrets` already exists, keep its credentials. Development mode cannot call a real Telegram bot. Set a distinct `COMPOSE_PROJECT_NAME` and `APP_PORT` in `.env` when another stack uses port 8080. Do not reuse production data or credentials for tests.

The application ingress is `127.0.0.1:8080` by default. Internal endpoints:

- `POST /telegram/webhook`
- `GET /health/live`
- `GET /health/ready`
- `GET /health/dependencies`
- `GET /metrics`

PostgreSQL and Redis have no host port mappings. All three services join the private backend network. Only `app` joins the egress network for outbound Telegram requests. Docker logs use the local driver with bounded rotation; the application emits JSON to stdout/stderr.

## Configuration and credentials

`BOT_ID`, `WORKERS`, `REDIS_POOL_SIZE` and `APP_PORT` are non-secret Compose configuration in `.env`. Set `BOT_ID` to the numeric ID from the bot identity before real use. The application reads `DATABASE_URL_FILE`, `REDIS_PASSWORD_FILE`, `BOT_TOKEN_FILE` and `WEBHOOK_SECRET_FILE` and `DATA_ENCRYPTION_KEY_FILE`. Host development may use the corresponding environment values. Never print these values or commit `.env` or `.secrets`.

The secret generator creates a mode-0700 parent directory. Individual files are mode 0444 so their read-only Compose secret mounts can be read by the non-root application and database/cache users; the protected parent prevents host users from traversing to them. Operators may use their own secret manager and stricter ownership-aware bind mounts instead.

PostgreSQL starts with a bootstrap administrative credential, creates separate non-superuser `tgm_migrator` and `tgm_app` roles, and revokes public database/schema creation. Normal `app` receives only the runtime DSN. `scripts/deploy.sh` mounts the migrator DSN solely into a one-shot invocation of the same application image. Migrations run before starting/replacing the application; startup does not silently migrate schemas.

Redis's default user is disabled. The `tgm` ACL user can access only `tgm:*` keys/channels and the explicit commands needed for publication, counters, sessions, health and restart detection. AOF with `appendfsync everysec` improves runtime recovery. Redis is rebuildable and counter/session loss is not durable business data recovery.

## Build and local checks

```sh
go test ./...
go test -race ./...
go vet ./...
scripts/ci.sh --core
docker compose build app
python3 professional-go-dockerization/scripts/verify_target.py --image tgm-v1:local --binary-path /app/tgm
```

`--core` runs formatting, module integrity, vet, unit/race and Compose configuration checks. `scripts/ci.sh --full` also runs `govulncheck`, real PostgreSQL/Redis integration tests, a Docker build, platform verification, and Trivy source and image scans. It needs a populated Go module cache (set `GO_MODULE_CACHE` if the default path is unavailable), a cached Trivy database and the pinned scanner image. Set `GOVULNCHECK` to an existing executable if it is not at `.engineering/tools/govulncheck`. Integration uses an isolated temporary database on the private Compose network and deletes only that database after the run; use synthetic credentials and an isolated local stack. Missing prerequisites fail the gate; no script installs system tools, publishes an image or pushes code.

The image uses a pure-Go build and a pinned distroless static Debian 13 non-root runtime. This preserves TLS roots, timezone/user assets and removes the build toolchain/shell from the shipped image. The executable's own `healthcheck` command probes liveness. CGO-disabled compatibility, exact image architecture, executable linkage, DNS/TLS and real service flows must be verified for the final build; a Dockerfile declaration alone is not evidence.

Pinned image digests appear in `Dockerfile` and `compose.yaml`. The versions were selected from locally available images and checked against official image documentation. Refresh versions/digests deliberately after vulnerability and compatibility checks; Redis is pinned to 8.2.13. Do not infer an up-to-date vulnerability scan from a digest pin. See [official Go image](https://hub.docker.com/_/golang), [PostgreSQL image](https://hub.docker.com/_/postgres), [Redis image](https://hub.docker.com/_/redis), and [distroless runtime documentation](https://github.com/GoogleContainerTools/distroless).

## Production deployment

Create protected secret files using an actual bot token, without putting that token into command arguments or source. Supply `BOT_TOKEN` through an existing protected environment/secret manager, then run:

```sh
python3 scripts/init-secrets.py
scripts/deploy.sh
scripts/smoke.sh
```

Configure a host TLS reverse proxy with a valid certificate and public HTTPS endpoint. Forward only `POST /telegram/webhook` to the loopback app port. Keep health, metrics and dependency endpoints private. Register the public webhook with Telegram using the same mounted webhook secret and the required update types. Registration is an external operator step; local deployment does not invent public reachability or Telegram credentials. Verify `getMe`, webhook delivery and the bot's actual group administrator rights in an authorized staging group before production moderation.

Do not expose ports 5432/6379 or publish the application's plaintext port publicly. Do not modify host firewall, reverse proxy, live groups or bot webhook as a side effect of local tests. Exact runtime/service evidence and unresolved product decisions belong in `.engineering/state.json` and the final validation report.

## Backup and recovery

```sh
scripts/backup.sh
scripts/restore-test.sh
scripts/restore.sh backups/SELECTED_BACKUP.dump tgm_restore_recovery
```

Backups are custom-format PostgreSQL dumps, created atomically under mode-0700/0600 local permissions. Set `BACKUP_DIR` to an approved destination; copy backups off-host, define retention and schedule the command through the operator's existing scheduler. Alert on a nonzero backup exit. Redis AOF is not a PostgreSQL backup. Back up `data_encryption_key` separately and securely: encrypted group links cannot be recovered from the database backup without the same key. Never rotate or replace it without a tested re-encryption procedure.

`restore.sh` restores to a new database whose name starts with `tgm_restore_`. It refuses existing databases and never replaces the primary database. Validate the restored database and tenant data, then deliberately update the runtime/migration DSNs to switch an application. `restore-test.sh` creates and drops only its own uniquely named disposable database, compares restored table counts, and retains the backup. A complete recovery drill must also verify application and policy/action continuity; table count alone is a structural restore check.

For Redis loss, restart/reconnect the application and let policy reconciliation rebuild from PostgreSQL. Sessions and counters may reset; do not claim their continuity. Do not flush live Redis casually.

## Upgrade and rollback

1. Back up and restore-test PostgreSQL.
2. Preserve the prior image ID/tag and protected configuration.
3. Run local gates and build the target image; verify native AMD64, non-root runtime and scans.
4. Run one-shot migrations with `scripts/deploy.sh`, then start the application.
5. Verify readiness, policy convergence, inbox/action backlog and a staging webhook journey.
6. Monitor error, unknown-action, dependency and revision-lag signals.

Rollback changes `APP_IMAGE` to a preserved compatible image and runs `docker compose up -d --no-build app`. Perform it only when the earlier executable understands the current schema. The initial migration is forward-only; do not undo a migration by dropping tables. Restore into a new database or apply a forward repair when schema compatibility prevents an application-only rollback. Container recreation preserves named volumes. Do not use `docker compose down -v`, global prune or destructive cleanup against operator data.
