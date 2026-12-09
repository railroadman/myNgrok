# Production deployment (single Linux host, Docker)

This guide runs the whole stack on one Linux server with Docker Compose:

```text
Internet ──80/443──> Caddy ──> frontend (nginx, Vue app)
                         └───> backend (Go gateway: API + agent WebSocket + tunnel proxy)
                                   └──> postgres (data volume)
```

Only Caddy publishes ports. PostgreSQL and the backend are reachable only on the
internal Docker network. Files used:
[`deploy/docker-compose.prod.yml`](../deploy/docker-compose.prod.yml),
[`deploy/.env.production.example`](../deploy/.env.production.example),
[`deploy/caddy/Caddyfile`](../deploy/caddy/Caddyfile).

The examples use `tunnel.example.com`; replace it with your domain.

## 1. Server

- Linux with a public IPv4 (and optionally IPv6) address; 1 vCPU / 1 GB RAM is enough to start.
- Docker Engine with the Compose plugin (`docker compose version` must work).
  Install from <https://docs.docker.com/engine/install/>.
- Git.
- Firewall: allow only SSH, 80/tcp, 443/tcp and 443/udp. Example with `ufw`:

  ```bash
  sudo ufw allow OpenSSH
  sudo ufw allow 80/tcp
  sudo ufw allow 443
  sudo ufw enable
  ```

## 2. DNS

Create both records at your DNS provider, pointing at the server:

```text
tunnel.example.com     A/AAAA  <server public address>
*.tunnel.example.com   A/AAAA  <server public address>
```

Check that a random name resolves before continuing:

```bash
dig +short check.tunnel.example.com
```

## 3. Get the code

```bash
git clone <your repository URL> myngrok
cd myngrok
```

All further commands run from this directory.

## 4. Wildcard certificate

Caddy obtains the certificate for `tunnel.example.com` itself. The wildcard
`*.tunnel.example.com` cannot be issued with the HTTP challenge, so you supply it.
One way, with certbot and a DNS TXT record:

```bash
sudo certbot certonly --manual --preferred-challenges dns -d '*.tunnel.example.com'
```

For automatic renewal use your DNS provider's certbot plugin instead of `--manual`
(a manual certificate must be renewed by hand every 90 days).

Copy the files where the compose file mounts them:

```bash
mkdir -p deploy/certs
sudo cp /etc/letsencrypt/live/tunnel.example.com/fullchain.pem deploy/certs/wildcard.crt
sudo cp /etc/letsencrypt/live/tunnel.example.com/privkey.pem   deploy/certs/wildcard.key
sudo chown "$USER" deploy/certs/*
chmod 600 deploy/certs/wildcard.key
```

`deploy/certs/` is git-ignored. After a renewal, copy the files again and run
`docker compose ... restart caddy`.

## 5. Configuration

```bash
cp deploy/.env.production.example deploy/.env.production
chmod 600 deploy/.env.production
openssl rand -hex 24   # POSTGRES_PASSWORD
openssl rand -hex 32   # JWT_ACCESS_SECRET
openssl rand -hex 32   # JWT_REFRESH_SECRET
```

Edit `deploy/.env.production`:

| Variable | Value |
|----------|-------|
| `PUBLIC_BASE_DOMAIN` | `tunnel.example.com` |
| `CADDY_EMAIL` | your e-mail for Let's Encrypt notices |
| `POSTGRES_PASSWORD` | the 24-byte hex value (hex only; it is embedded in a URL) |
| `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET` | two different 32-byte hex values |
| `LOG_LEVEL` | `info` (or `debug`, `warn`, `error`) |
| `TUNNEL_REQUEST_TIMEOUT` | `30s` |

The compose file derives the rest: `APP_ENV=production` (secure cookies),
`DATABASE_URL` for the internal `postgres` service, and
`CORS_ALLOWED_ORIGINS=https://<PUBLIC_BASE_DOMAIN>` (required: in production the
gateway rejects browser requests from any origin not listed).
`deploy/.env.production` is git-ignored.

## 6. Start

```bash
docker compose -f deploy/docker-compose.prod.yml --env-file deploy/.env.production up -d --build
```

To save typing, define an alias for this session:

```bash
alias dc='docker compose -f deploy/docker-compose.prod.yml --env-file deploy/.env.production'
```

On first start PostgreSQL initialises the `tunnel` database and the gateway
creates all tables (see [database.md](database.md)). Check:

```bash
dc ps                                    # all four services "running"/"healthy"
dc logs backend | grep "server listening"
curl -fsS https://tunnel.example.com/health/ready   # {"status":"ok"}
```

## 7. First use

1. Open `https://tunnel.example.com`, register an account and sign in.
2. **Tokens** → create an agent token and copy it (it is shown once).
3. On the machine with the local service (e.g. port 3000), run the agent:

   ```bash
   tunnel-agent http 3000 --token <AGENT_TOKEN> \
     --gateway wss://tunnel.example.com/api/v1/agent/connect
   ```

   Builds and service setup: [windows-agent.md](windows-agent.md),
   [systemd-agent.md](systemd-agent.md), [agent-releases.md](agent-releases.md).
4. **Tunnels** shows the public URL `https://<subdomain>.tunnel.example.com`.
   Click the subdomain for its 30-day activity and to set its active threshold.

## Updating

```bash
git pull
dc up -d --build
```

New migrations are applied automatically when the backend restarts. Take a
backup first.

## Backups

```bash
dc exec -T postgres pg_dump -U tunnel -d tunnel | gzip > "myngrok-$(date +%F).sql.gz"
```

Run it from cron and copy the file off the server. Restore into an empty stack:

```bash
dc stop backend
gunzip -c myngrok-YYYY-MM-DD.sql.gz | dc exec -T postgres psql -U tunnel -d tunnel -v ON_ERROR_STOP=1
dc start backend
```

The restore expects an empty `tunnel` database. To start over completely,
`dc down -v` deletes **all** data volumes (database and Caddy certificates).

## Routing reference

The root domain serves the Vue control plane. Caddy proxies `/api/`, `/health/`
and `/metrics` to the Go backend; everything else on the root domain goes to the
frontend. Every `*.tunnel.example.com` host is proxied unchanged to the backend,
which selects the tunnel by its `Host` header. The agent WebSocket
(`/api/v1/agent/connect`) goes through the same Caddy route.

## Security checklist

- Unique values for `POSTGRES_PASSWORD`, `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET`.
- Only ports 80/443 (and SSH) open; never publish PostgreSQL or backend port 8080.
- The supplied Caddyfile forwards `/metrics` publicly. If you do not want that,
  remove `/metrics` from the `@backend` matcher in `deploy/caddy/Caddyfile`.
- Read the [audit notes](audit.md) for known limitations.
