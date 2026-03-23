# Kalyx

Backend skeleton pentru platforma Kalyx, conform specificației din `Arhitectura.md`.

Deploy rapid: vezi `DEPLOY.md`.

## Start rapid

1. Copiază `.env.example` în `.env` și completează valorile necesare.
2. Rulează:

```bash
docker compose up -d --build
```

`kalyx-api` rulează automat migrațiile SQL la startup (`db/migrations` -> `schema_migrations`).
Installerul interactiv cere și:
- DNS/domain public (`PUBLIC_DOMAIN`)
- porturi stream HTTP/HTTPS (`STREAM_HTTP_PORT`, `STREAM_HTTPS_PORT`)
- opțional setup SSL Let's Encrypt (automat)
- dacă lipsesc, poate instala automat Docker + Docker Compose plugin (Ubuntu/Debian)

Pentru skeleton LB (Phase 2):

```bash
docker compose -f docker-compose.lb.yml up -d --build
```

Notă: `docker-compose.lb.yml` pornește și un Redis local pentru lease/revocation.

## Server nou: cheie SSH pentru GitHub (repo privat)

Dacă repo-ul e privat, pe un server nou ai nevoie de o cheie SSH ca să poți face `git clone`/`git pull` fără user/parolă.

Installer-ul `scripts/install.sh` are acum suport: dacă alegi un URL de tip SSH (ex: `git@github.com:mirelsen/kalyx.git`) și nu există cheie, o generează automat și îți afișează `id_ed25519.pub` ca să o adaugi în GitHub.

Manual (dacă vrei tu):

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t ed25519 -C "kalyx@$(hostname)" -f ~/.ssh/id_ed25519 -N ""
cat ~/.ssh/id_ed25519.pub
```

Apoi în GitHub:
- `Settings` -> `SSH and GPG keys` -> `New SSH key` -> lipești cheia publică.

Verificare (opțional):

```bash
ssh -T git@github.com
```

3. Verifică:
- `GET http://localhost/healthz`
- Creează un admin bootstrap în `.env`:
  - `ADMIN_USERNAME=admin`
  - `ADMIN_PASSWORD=admin123` (schimbă în producție)
  - `INTERNAL_API_TOKEN=<token-random-lung>`
- Creează o linie cu Basic Auth:
  - `POST http://localhost/api/lines`
  - Header: `Authorization: Basic <base64(admin:admin123)>`
  - JSON body:
    - `{"username":"test","password":"test123","owner_reseller_id":1,"max_connections":1}`
- Apoi verifică:
  - `GET http://localhost/player_api.php?username=test&password=test123`
  - `GET http://localhost/get.php?username=test&password=test123&type=m3u_plus&output=m3u8`
  - `GET http://localhost:8088/live/<jwt>/<stream_id>.m3u8` (LB auth_request)
  - `GET http://localhost/p/<playlist_key>` (returnează M3U cu link playback semnat)

Variabile utile pentru LB în `.env`:
- `LB_NODE_NAME`
- `LB_PUBLIC_IP`
- `LB_ID`
- `MAIN_HEARTBEAT_URL`
- `MAIN_HEARTBEAT_URLS` (fallback-uri separate prin virgulă)
- `LB_DNS_ALIASES` (aliasuri DNS LB separate prin virgulă)
- `MAIN_UI_DNS` (DNS dedicat pentru UI pe 8443)
- `MAIN_DNS_ALIASES` (aliasuri DNS stream MAIN separate prin virgulă)
- `MAIN_LB_REVOKE_URL`
- `LB_IDLE_TIMEOUT_SEC`
- `PLAYBACK_SESSION_IDLE_SEC`
- `PLAYBACK_JWT_TTL_SEC`
- `FFMPEG_BIN`
- `FFMPEG_OUTPUT_ROOT`
- `STREAM_SOURCE_TEMPLATE` (ex: `udp://source/{stream_id}`)

Revocare token/JTI (LB intern):
- `POST http://localhost:8081/internal/revoke`
- Header: `Authorization: Bearer <INTERNAL_API_TOKEN>`
- JSON (exemplu): `{"jti":"abc-123","ttl_seconds":3600}` sau `{"token":"<jwt>","ttl_seconds":3600}`

Revocare token/JTI (MAIN admin API):
- `POST http://localhost/api/admin/revocations`
- Basic Auth admin
- JSON (exemplu): `{"jti":"abc-123","ttl_seconds":3600}`

IP Pool (MAIN admin API):
- `GET http://localhost/api/admin/ip-pool`
- `POST http://localhost/api/admin/ip-pool`
- `PATCH http://localhost/api/admin/ip-pool/{id}`

Migration history (MAIN admin API):
- `GET http://localhost/api/admin/migrations`

Metrici LB utile:
- `kalyx_lb_active_sessions`
- `kalyx_lb_active_sessions_per_line{line_id="..."}`
- `kalyx_lb_rejected_sessions`

## Structură

- `cmd/api` - API public + endpointuri compatibilitate
- `cmd/worker` - worker jobs skeleton
- `cmd/main-agent` - main-agent skeleton
- `internal/api` - routing/middleware handlers
- `internal/config` - config loader din env
- `db/migrations` - migrații SQL Phase 1
- `deploy/nginx` - config nginx pentru MAIN
- `docker-compose.lb.yml` - stack LB skeleton (nginx + lb-agent)

## Notă

Implementarea include acum și bază de Phase 2 pentru LB: validare JWT prin `auth_request` și heartbeat către MAIN. Endpointurile admin/reseller suportă autentificare reală din tabela `users` (Basic Auth), iar fallback-ul header-based rămâne doar pentru dezvoltare locală.
