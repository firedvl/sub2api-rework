# Deploying Sub2API Rework

This directory contains files for deploying Sub2API on Linux servers and Apple-silicon Macs.

> **Which product do you get?** The default image, `docker-deploy.sh` and
> `install.sh` come from upstream and install upstream Sub2API. To run Rework,
> follow [Install Rework](#install-rework) and set `SUB2API_IMAGE`. Never start a
> Rework database with an upstream image: both projects use the same migration
> numbers for different changes.

## Deployment Methods

| Method | Best For | Setup Wizard |
|--------|----------|--------------|
| **Docker Compose** (recommended) | Quick setup, all-in-one | Not needed (auto-setup) |
| **Apple container** | Native local stack on macOS 26 | Not needed (auto-setup) |
| **Binary Install** | Upstream releases on servers with systemd | Web-based wizard |

## Files

| File | Description |
|------|-------------|
| `docker-compose.yml` | Docker Compose configuration (named volumes) |
| `docker-compose.local.yml` | Docker Compose configuration (local directories, easy migration) |
| `docker-deploy.sh` | Prepares a Docker deployment of upstream Sub2API |
| `apple-container.sh` | Native Apple `container` lifecycle script |
| `APPLE_CONTAINER.md` | Apple `container` deployment and operations guide |
| `.env.example` | Container environment variables template |
| `DOCKER.md` | Notes for the container image |
| `install.sh` | Installs the upstream binary |
| `sub2api.service` | Systemd service unit file |
| `updater/` | Restricted updater policy, Compose override, and hardened systemd unit examples |
| `DATAMANAGEMENTD_CN.md`, `install-datamanagementd.sh`, `sub2api-datamanagementd.service` | Not used. The app no longer supports `datamanagementd`; use **Settings > Backup** |
| `config.example.yaml` | Example configuration file |
| `EDGE_SECURITY.md` | Reverse proxy, CDN/WAF, trusted proxy, and ingress hardening guide |

---

## Apple container Deployment

Apple-silicon Macs running macOS 26 can run the complete Sub2API, PostgreSQL, and Redis stack with Apple `container` 1.1.0 or newer:

```bash
./apple-container.sh init
./apple-container.sh up
./apple-container.sh status
./apple-container.sh logs app -f
```

The script uses Apple named volumes, starts dependencies in order, and performs live readiness checks. It does not provide a continuous restart supervisor; run `./apple-container.sh up` after a host reboot. Docker Compose remains the recommended production deployment path.

See [APPLE_CONTAINER.md](./APPLE_CONTAINER.md) for configuration, upgrades, persistence, networking behavior, and limitations.

---

## Docker Deployment (Recommended)

### Install Rework

You need Docker Compose 2.24 or newer. `docker compose version` prints yours.
Start in a new directory. Stop if any command fails. For an existing installation,
follow [Back Up, Update and Roll Back](#back-up-update-and-roll-back).

```bash
git clone https://github.com/firedvl/sub2api-rework.git &&
  cd sub2api-rework/deploy &&
  mkdir -p data postgres_data redis_data &&
  (umask 077 && set -C && cat .env.example > .env)
```

Run `openssl rand -hex 32` three times to create three different secrets. Then
edit these lines in `.env`. Change the existing lines instead of adding new ones:
the host updater rejects a file with two `SUB2API_IMAGE` lines.

| Variable | Set it to |
|---|---|
| `SUB2API_IMAGE` | `ghcr.io/firedvl/sub2api-rework:<version>`, with a version from the [releases](https://github.com/firedvl/sub2api-rework/releases) and without the `v` |
| `BIND_HOST` | `127.0.0.1` for setup. The sample publishes the port on all interfaces. Check [edge security](./EDGE_SECURITY.md) before allowing remote access |
| `POSTGRES_PASSWORD` | The first secret |
| `JWT_SECRET` | The second secret |
| `TOTP_ENCRYPTION_KEY` | The third secret |
| `TZ` | Your time zone, such as `America/New_York`. It decides when a new day starts in usage statistics |
| `RUN_MODE` | `simple` if you are the only user. It skips balances and creates one group per provider. Keep `standard` to manage users, balances and routing |

Start the stack. Repeat the second command until all three services are healthy:

```bash
docker compose -f docker-compose.local.yml up -d
docker compose -f docker-compose.local.yml ps
```

### First Request

1. Print the generated login, save it, then delete the file:
   ```bash
   docker compose -f docker-compose.local.yml exec sub2api cat /app/data/admin-bootstrap.json
   docker compose -f docker-compose.local.yml exec sub2api rm /app/data/admin-bootstrap.json
   ```
2. Open `http://127.0.0.1:8080` on the host and sign in. For a remote host,
   forward the port over SSH first.
3. In standard mode, open **Models & Routing** and create a group for your
   provider. The built-in `default` group is for Anthropic.
4. Open **Accounts**, add a provider account to the group and test it. The test
   sends a real request.
5. In standard mode, open **Users** and choose **Deposit** for your own user. A
   zero balance makes every request fail with `403 INSUFFICIENT_BALANCE`.
6. Open **API Keys**, create a key and select the group.
7. Choose **Use Key** on the new key and copy the settings for your client.
   Claude Code uses the root address, such as `https://gateway.example.com`.
   Codex and other OpenAI-compatible clients use `https://gateway.example.com/v1`.

### Upstream Script

`docker-deploy.sh` downloads upstream's Compose file, creates the secrets and
prepares a new directory. It installs upstream Sub2API, not Rework, and stops if
the directory already holds a deployment. It saves `docker-compose.local.yml` as
`docker-compose.yml`, so the commands afterwards are `docker compose up -d` and
`docker compose logs -f sub2api`.

### Deployment Version Comparison

| Version | Data Storage | Migration | Best For |
|---------|-------------|-----------|----------|
| **docker-compose.local.yml** | Local directories (./data, ./postgres_data, ./redis_data) | ✅ Easy (tar entire directory) | Production, need frequent backups/migration |
| **docker-compose.yml** | Named volumes (/var/lib/docker/volumes/) | ⚠️ Requires docker commands | Simple setup, don't need migration |

**Recommendation:** Use `docker-compose.local.yml` for easier data management and migration.

### How Auto-Setup Works

When using Docker Compose with `AUTO_SETUP=true`:

1. On first run, the system automatically:
   - Connects to PostgreSQL and Redis
   - Applies database migrations (SQL files in `backend/migrations/*.sql`) and records them in `schema_migrations`
   - Generates JWT secret (if not provided)
   - Creates admin account (email/password generated when absent; supplied passwords must be 8-72 bytes)
   - Writes config.yaml

2. No manual Setup Wizard needed - just configure `.env` and start

3. When either administrator value is generated, setup saves the login email
   and generated password to `admin-bootstrap.json` in the application data
   directory with mode `0600`. For local-directory Compose, that is
   `data/admin-bootstrap.json`. Inspect it privately, secure the credentials,
   then remove the file. Explicitly supplied passwords are not copied there.
   Startup logs show the path only. An existing file or symlink stops fresh
   bootstrap before insertion. If insertion fails, the file stays because the
   database outcome may be unknown; inspect the database and saved credentials
   before removing the file and retrying. Existing users/admins skip bootstrap.

### Startup and Database Recovery

Sub2API applies database migrations during application startup. PostgreSQL can
remain in its recovery/startup phase briefly after a host or Docker daemon
restart. The application retries transient PostgreSQL startup and connection
errors with bounded exponential backoff, then starts automatically when the
database becomes ready. Authentication errors, migration checksum mismatches,
SQL errors, and other permanent configuration or data errors fail immediately.

Both Compose files use `pg_isready` to check whether PostgreSQL accepts
connections. Only `docker-compose.yml` also runs `SELECT 1`. A healthy
`docker-compose.local.yml` database can still reject the application's login.
`depends_on: condition: service_healthy` orders a fresh start. The application
still needs retries when Docker restores containers after a host restart.

For systemd deployments, keep `Restart=always` and `RestartSec` configured in
`sub2api.service`; the application retry covers transient database startup,
while systemd remains the supervisor for permanent process exits. For
Kubernetes, use a PostgreSQL readiness probe and retain the Sub2API startup
retry behavior; configure the application liveness probe separately so a
database recovery period is not treated as a permanent process failure.

### Database Migration Notes (PostgreSQL)

- Migrations are applied in lexicographic order (e.g. `001_...sql`, `002_...sql`).
- `schema_migrations` tracks applied migrations (filename + checksum).
- Migrations are forward-only; rollback requires a DB backup restore or a manual compensating SQL script.

### Commands

For **local directory version** (docker-compose.local.yml):

```bash
# Start services
docker compose -f docker-compose.local.yml up -d

# Stop services
docker compose -f docker-compose.local.yml down

# View logs
docker compose -f docker-compose.local.yml logs -f sub2api

# Restart Sub2API only
docker compose -f docker-compose.local.yml restart sub2api

# Remove all data (caution!)
docker compose -f docker-compose.local.yml down
rm -rf data/ postgres_data/ redis_data/
```

For **named volumes version** (docker-compose.yml):

```bash
# Start services
docker compose up -d

# Stop services
docker compose down

# View logs
docker compose logs -f sub2api

# Restart Sub2API only
docker compose restart sub2api

# Remove all data (caution!)
docker compose down -v
```

### Back Up, Update and Roll Back

If the [host updater](../docs/UPDATER.md) is installed, use it. It makes a
verified backup before each install. Do not replace its containers by hand.

For a manual update of the local-directory stack, run these steps from
`deploy/`. On macOS, substitute `shasum -a 256` for `sha256sum` throughout.

1. Save the database and settings in a new private directory outside the checkout.
   ```bash
   (
     set -e
     umask 077
     backup=$(mktemp -d "$HOME/sub2api-backup.XXXXXXXX")
     cp .env "$backup/env.backup"
     docker compose -f docker-compose.local.yml exec -T sub2api \
       cat /app/data/config.yaml > "$backup/config.yaml"
     docker compose -f docker-compose.local.yml exec -T postgres \
       sh -c 'pg_dump -Fc -U "$POSTGRES_USER" "$POSTGRES_DB"' > "$backup/database.dump"
     docker compose -f docker-compose.local.yml exec -T postgres \
       pg_restore --exit-on-error --file=/dev/null < "$backup/database.dump"
     cd "$backup"
     sha256sum env.backup config.yaml database.dump > SHA256SUMS
     printf 'Backup complete at %s\n' "$backup"
   )
   ```
2. Stop if the command fails or prints no completion message. Copy the completed
   directory securely off the host. It contains secrets. Test the restore below
   before updating. The archive read above cannot prove the restored data is usable.
3. Set `SUB2API_IMAGE` in `.env` to the new Rework version. Replace the application only.
   ```bash
   docker compose -f docker-compose.local.yml pull sub2api &&
     docker compose -f docker-compose.local.yml up -d --no-deps sub2api
   ```
4. Check `http://127.0.0.1:8080/health` and send one request.

**Test the restore.** Set `BACKUP` to the absolute path printed in step 1.
Use a trusted copy and allow space for another database. This example creates
`sub2api_restore` in the same cluster. It stops if that name is already in use.

```bash
(
  set -e
  (cd "${BACKUP:?Set BACKUP to the saved directory}" && sha256sum -c SHA256SUMS)
  docker compose -f docker-compose.local.yml exec -T postgres sh -ec '
    createdb -U "$POSTGRES_USER" -T template0 sub2api_restore
    pg_restore -U "$POSTGRES_USER" --exit-on-error --single-transaction -d sub2api_restore
    psql -X -U "$POSTGRES_USER" -d sub2api_restore -v ON_ERROR_STOP=1 \
      -c "SELECT count(*) FROM schema_migrations"
  ' < "$BACKUP/database.dump"
)
```

Check the migration count and representative records against the source.
Remove the test database only after confirming it is disposable.

**Roll back.** An older image cannot undo a migration. Stop the application,
preserve the current database and settings, and check what changed since the
backup. If the schema changed, restore the pre-update archive to a separate
database as above and verify it before switching. Keep the original database
intact. Reconcile later writes and Redis state before reopening traffic.
Use the previous image, matching settings and encryption key, and the verified
database name. Check the database target for both the app and future backups.
Start the old application only after these checks pass.

For scheduled backups, open **Settings > Backup**. It needs S3-compatible storage
and a fixed `TOTP_ENCRYPTION_KEY`.

### Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `POSTGRES_PASSWORD` | **Yes** | - | PostgreSQL password |
| `JWT_SECRET` | No | *(auto-generated)* | Signs console logins. The first start saves it in the database; later changes have no effect |
| `TOTP_ENCRYPTION_KEY` | **Recommended** | *(new on every start)* | Encrypts stored secrets, such as 2FA and the S3 backup key. Keep it fixed and back it up |
| `SERVER_PORT` | No | `8080` | Server port |
| `ADMIN_EMAIL` | No | *(random when absent)* | Admin login email |
| `ADMIN_PASSWORD` | No | *(random when absent)* | Admin password, 8-72 bytes |
| `TZ` | No | `Asia/Shanghai` | Time zone for usage days, reports and logs |
| `RUN_MODE` | No | `standard` | `simple` skips balances and multi-user features |
| `UPDATE_GITHUB_TOKEN` | No | *(empty)* | Token for `api.github.com` release checks only; asset downloads remain anonymous. |
| `SUB2API_IMAGE` | **For Rework** | `weishaw/sub2api:latest` | Application image. The default is upstream's; the restricted updater pins this to an approved digest. |
| `GEMINI_OAUTH_CLIENT_ID` | No | *(builtin)* | Google OAuth client ID (Gemini OAuth). Leave empty to use the built-in Gemini CLI client. |
| `GEMINI_OAUTH_CLIENT_SECRET` | No | *(builtin)* | Google OAuth client secret (Gemini OAuth). Leave empty to use the built-in Gemini CLI client. |
| `GEMINI_OAUTH_SCOPES` | No | *(default)* | OAuth scopes (Gemini OAuth) |
| `GEMINI_QUOTA_POLICY` | No | *(empty)* | JSON overrides for Gemini local quota simulation (Code Assist only). |

The current Compose file passes [.env.example](./.env.example) settings to
the gateway. For a manually managed stack, apply changes with
`docker compose -f docker-compose.local.yml up -d --no-deps sub2api`.

For an updater-managed stack, keep the saved Compose files intact. Recovery
checks their hashes against the backup. Plan configuration changes as a
maintenance operation using the [updater guide](../docs/UPDATER.md#two-stage-destructive-recovery).

Older manually managed Compose files pass only the settings they list, and
their logs grow without a limit. To change that, copy `env_file`, `logging` and
`stop_grace_period` from the current file. Your `.env` may hold values that had no
effect until now, such as `SERVER_H2C_ENABLED=true` and `LOG_FORMAT=json`. Check it
first.

[config.example.yaml](./config.example.yaml) lists more options. Set those in
`data/config.yaml` and restart Sub2API. A setting in `.env` wins over the file.

### Easy Migration (Local Directory Version)

When using `docker-compose.local.yml`, all data is stored in local directories, making migration simple:

```bash
# On source server: Stop services and create archive
cd /path/to/deployment
docker compose -f docker-compose.local.yml down
cd ..
tar czf sub2api-complete.tar.gz deployment/

# Transfer to new server
scp sub2api-complete.tar.gz user@new-server:/path/to/destination/

# On new server: Extract and start
tar xzf sub2api-complete.tar.gz
cd deployment/
docker compose -f docker-compose.local.yml up -d
```

Your entire deployment (configuration + data) is migrated!

---

## Gemini OAuth Configuration

Sub2API supports three methods to connect to Gemini:

### Method 1: Code Assist OAuth (Recommended for GCP Users)

**No configuration needed** - always uses the built-in Gemini CLI OAuth client (public).

1. Leave `GEMINI_OAUTH_CLIENT_ID` and `GEMINI_OAUTH_CLIENT_SECRET` empty
2. In the Admin UI, create a Gemini OAuth account and select **"Code Assist"** type
3. Complete the OAuth flow in your browser

> Note: Even if you configure `GEMINI_OAUTH_CLIENT_ID` / `GEMINI_OAUTH_CLIENT_SECRET` for AI Studio OAuth,
> Code Assist OAuth will still use the built-in Gemini CLI client.

**Requirements:**
- Google account with access to Google Cloud Platform
- A GCP project (auto-detected or manually specified)

**How to get Project ID (if auto-detection fails):**
1. Go to [Google Cloud Console](https://console.cloud.google.com/)
2. Click the project dropdown at the top of the page
3. Copy the Project ID (not the project name) from the list
4. Common formats: `my-project-123456` or `cloud-ai-companion-xxxxx`

### Method 2: AI Studio OAuth (For Regular Google Accounts)

Requires your own OAuth client credentials.

**Step 1: Create OAuth Client in Google Cloud Console**

1. Go to [Google Cloud Console - Credentials](https://console.cloud.google.com/apis/credentials)
2. Create a new project or select an existing one
3. **Enable the Generative Language API:**
   - Go to "APIs & Services" → "Library"
   - Search for "Generative Language API"
   - Click "Enable"
4. **Configure OAuth Consent Screen** (if not done):
   - Go to "APIs & Services" → "OAuth consent screen"
   - Choose "External" user type
   - Fill in app name, user support email, developer contact
   - Add scopes: `https://www.googleapis.com/auth/generative-language.retriever` (and optionally `https://www.googleapis.com/auth/cloud-platform`)
   - Add test users (your Google account email)
5. **Create OAuth 2.0 credentials:**
   - Go to "APIs & Services" → "Credentials"
   - Click "Create Credentials" → "OAuth client ID"
   - Application type: **Web application** (or **Desktop app**)
   - Name: e.g., "Sub2API Gemini"
   - Authorized redirect URIs: Add `http://localhost:1455/auth/callback`
6. Copy the **Client ID** and **Client Secret**
7. **⚠️ Publish to Production (IMPORTANT):**
   - Go to "APIs & Services" → "OAuth consent screen"
   - Click "PUBLISH APP" to move from Testing to Production
   - **Testing mode limitations:**
     - Only manually added test users can authenticate (max 100 users)
     - Refresh tokens expire after 7 days
     - Users must be re-added periodically
   - **Production mode:** Any Google user can authenticate, tokens don't expire
   - Note: For sensitive scopes, Google may require verification (demo video, privacy policy)

**Step 2: Configure Environment Variables**

```bash
GEMINI_OAUTH_CLIENT_ID=your-client-id.apps.googleusercontent.com
GEMINI_OAUTH_CLIENT_SECRET=GOCSPX-your-client-secret
```

**Step 3: Create Account in Admin UI**

1. Create a Gemini OAuth account and select **"AI Studio"** type
2. Complete the OAuth flow
   - After consent, your browser will be redirected to `http://localhost:1455/auth/callback?code=...&state=...`
   - Copy the full callback URL (recommended) or just the `code` and paste it back into the Admin UI

### Method 3: API Key (Simplest)

1. Go to [Google AI Studio](https://aistudio.google.com/app/apikey)
2. Click "Create API key"
3. In Admin UI, create a Gemini **API Key** account
4. Paste your API key (starts with `AIza...`)

### Comparison Table

| Feature | Code Assist OAuth | AI Studio OAuth | API Key |
|---------|-------------------|-----------------|---------|
| Setup Complexity | Easy (no config) | Medium (OAuth client) | Easy |
| GCP Project Required | Yes | No | No |
| Custom OAuth Client | No (built-in) | Yes (required) | N/A |
| Rate Limits | GCP quota | Standard | Standard |
| Best For | GCP developers | Regular users needing OAuth | Quick testing |

---

## Binary Installation

For servers using systemd. `install.sh` installs upstream Sub2API, not Rework.

### One-Line Installation

```bash
curl -sSL https://raw.githubusercontent.com/Wei-Shaw/sub2api/main/deploy/install.sh | sudo bash
```

### Manual Installation

1. Download the latest release from [GitHub Releases](https://github.com/Wei-Shaw/sub2api/releases)
2. Extract and copy the binary to `/opt/sub2api/`
3. Copy `sub2api.service` to `/etc/systemd/system/`
4. Run:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable sub2api
   sudo systemctl start sub2api
   ```
5. Open the Setup Wizard in your browser to complete configuration

### Commands

```bash
# Install
sudo ./install.sh

# Upgrade
sudo ./install.sh upgrade

# Uninstall
sudo ./install.sh uninstall
```

### Service Management

```bash
# Start the service
sudo systemctl start sub2api

# Stop the service
sudo systemctl stop sub2api

# Restart the service
sudo systemctl restart sub2api

# Check status
sudo systemctl status sub2api

# View logs
sudo journalctl -u sub2api -f

# Enable auto-start on boot
sudo systemctl enable sub2api
```

### Configuration

#### Server Address and Port

During installation, you will be prompted to configure the server listen address and port. These settings are stored in the systemd service file as environment variables.

To change after installation:

1. Edit the systemd service:
   ```bash
   sudo systemctl edit sub2api
   ```

2. Add or modify:
   ```ini
   [Service]
   Environment=SERVER_HOST=0.0.0.0
   Environment=SERVER_PORT=3000
   ```

3. Reload and restart:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl restart sub2api
   ```

#### Gemini OAuth Configuration

If you need to use AI Studio OAuth for Gemini accounts, add the OAuth client credentials to the systemd service file:

1. Edit the service file:
   ```bash
   sudo nano /etc/systemd/system/sub2api.service
   ```

2. Add your OAuth credentials in the `[Service]` section (after the existing `Environment=` lines):
   ```ini
   Environment=GEMINI_OAUTH_CLIENT_ID=your-client-id.apps.googleusercontent.com
   Environment=GEMINI_OAUTH_CLIENT_SECRET=GOCSPX-your-client-secret
   ```

3. Reload and restart:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl restart sub2api
   ```

> **Note:** Code Assist OAuth does not require any configuration - it uses the built-in Gemini CLI client.
> See the [Gemini OAuth Configuration](#gemini-oauth-configuration) section above for detailed setup instructions.

#### Application Configuration

The Setup Wizard creates `/opt/sub2api/config.yaml`. Back up this file before you
uninstall: `install.sh uninstall` deletes `/opt/sub2api`.

### Prerequisites

- Linux server (Ubuntu 20.04+, Debian 11+, CentOS 8+, etc.)
- PostgreSQL 14+
- Redis 6+
- systemd

### Directory Structure

```
/opt/sub2api/
├── sub2api              # Main binary
├── sub2api.backup       # Backup (after upgrade)
├── config.yaml          # Configuration file
└── data/                # Runtime data
```

---

## Troubleshooting

### Docker

For **local directory version**:

```bash
# Check container status
docker compose -f docker-compose.local.yml ps

# View detailed logs
docker compose -f docker-compose.local.yml logs --tail=100 sub2api

# Check database connection
docker compose -f docker-compose.local.yml exec postgres pg_isready

# Check Redis connection
docker compose -f docker-compose.local.yml exec redis redis-cli ping

# Restart all services
docker compose -f docker-compose.local.yml restart

# Check data directories
ls -la data/ postgres_data/ redis_data/
```

For **named volumes version**:

```bash
# Check container status
docker compose ps

# View detailed logs
docker compose logs --tail=100 sub2api

# Check database connection
docker compose exec postgres pg_isready

# Check Redis connection
docker compose exec redis redis-cli ping

# Restart all services
docker compose restart
```

### Binary Install

```bash
# Check service status
sudo systemctl status sub2api

# View recent logs
sudo journalctl -u sub2api -n 50

# Check config file
sudo cat /opt/sub2api/config.yaml

# Check PostgreSQL
sudo systemctl status postgresql

# Check Redis
sudo systemctl status redis
```

### Common Issues

1. **Port already in use**: Change `SERVER_PORT` in `.env` or systemd config
2. **Database connection failed**: Check PostgreSQL is running and credentials are correct
3. **Redis connection failed**: Check Redis is running and password is correct
4. **Permission denied**: Ensure proper file ownership for binary install

---

## TLS Fingerprint Configuration

Sub2API supports TLS fingerprint simulation to make requests appear as if they come from the official Claude CLI (Node.js client).

> **💡 Tip:** Visit **[tls.sub2api.org](https://tls.sub2api.org/)** to get TLS fingerprint information for different devices and browsers.

Turn it on for each account in the account's edit dialog, under **TLS Fingerprint
Simulation**. The built-in default matches Claude Code on Node.js 24.x.

To use other values, open **Accounts > More Actions > TLS Fingerprint Profiles**,
add a profile, then select it in the account. The `gateway.tls_fingerprint`
settings in `config.yaml` have no effect.
