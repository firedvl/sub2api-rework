# Sub2API Rework Container Image

Sub2API is an AI API gateway that shares subscription and API accounts through one set of API keys.

## Quick Start

Use the Compose files in the
[deployment guide](https://github.com/firedvl/sub2api-rework/blob/main/deploy/README.md#install-rework).
They include PostgreSQL, Redis and persistent storage.

## Startup and Database Recovery

Sub2API runs database migrations while starting. PostgreSQL may still be
recovering briefly after a host or Docker daemon restart. The application
retries transient PostgreSQL startup and connection errors with bounded
exponential backoff, then continues startup when the database is ready.
Permanent errors such as invalid credentials, migration checksum mismatches,
SQL errors, and incompatible data fail immediately.

Both Compose files run `pg_isready`. Only `docker-compose.yml` also runs
`SELECT 1`. With `docker-compose.local.yml`, a healthy PostgreSQL container
can still reject the application's login. `depends_on: condition: service_healthy`
orders a fresh start. The application still needs retries when Docker restores
containers after a host restart.

## Environment Variables

These variables configure a container that uses your own PostgreSQL and Redis.
Mount a volume at `/app/data`: it holds the configuration and the install lock.

| Variable | Default | Description |
|----------|---------|-------------|
| `AUTO_SETUP` | `false` | `true` configures the first start from these variables. Otherwise the setup wizard opens |
| `DATABASE_HOST`, `DATABASE_PORT` | `localhost`, `5432` | PostgreSQL address |
| `DATABASE_USER`, `DATABASE_PASSWORD`, `DATABASE_DBNAME` | `postgres`, empty, `sub2api` | PostgreSQL login and database |
| `DATABASE_SSLMODE` | `disable` | PostgreSQL TLS mode |
| `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` | `localhost`, `6379`, empty | Redis connection |
| `SERVER_PORT` | `8080` | Port inside the container |

The backup page uses the PostgreSQL 18 tools in this image. Use PostgreSQL 17 or
18; an older server cannot restore their backups.

## Image Tags

- `ghcr.io/firedvl/sub2api-rework:<version>` - one release, such as `0.2.3-rework.32`
- `ghcr.io/firedvl/sub2api-rework:latest` - the newest release

Releases with "(Simple)" in the title contain only `linux/amd64`. The others also
contain `linux/arm64`.

## Links

- [GitHub Repository](https://github.com/firedvl/sub2api-rework)
- [Releases](https://github.com/firedvl/sub2api-rework/releases)
