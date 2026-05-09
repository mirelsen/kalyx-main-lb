SPEC ARHITECTURĂ – KALYX (RO)
Versiune: v0.1 (Skeleton solid)

0) Identitate proiect
- Nume proiect: Kalyx
- Repo unic: kalyx (main + lb în același repo)
- Branding UI: "Kalyx" (UI în engleză), dar arhitectura nu depinde de UI.
- Nu include termeni “iptv” în branding, doar în endpointuri compatibile (get.php, player_api.php etc.)

1) Obiectiv
Construirea unei platforme IPTV delivery-only (fără transcoding/GPU):
- MAIN (control plane): DB + API + UI + workers + (delivery plane): Nginx + agent + ffmpeg copy-segmentation (on-demand)
- LB (delivery plane): Nginx + agent + ffmpeg copy-segmentation (on-demand)
- Compatibilitate cu aplicații tip Xtream-like (endpointuri clasice)
- Suport resellers/subresellers (multi-tenant), fără tabele duplicate per reseller
- Valabilitate linii (abonamente 1/2/3/6/12 luni, max 1 an, plus test de 24h)
- Max connections enforcement pe playback (consistent între LB-uri)
- DNS Pool + IP Pool (waiting room) pentru routing și failover (manual la început, automatizabil ulterior)
- Securitate: firewall, rate limit, anti-scan, anti-abuse, audit logs, token playback

2) Principii arhitecturale (reguli stricte)
- MAIN este singurul care decriptează parole (password_enc). Cheia de criptare există DOAR pe MAIN.
- LB-urile nu au acces la cheia de criptare și nu pot vedea parole în clar.
- Nici DB, nici Redis nu sunt expuse public. Doar internal/local.
- Playback (m3u8/ts) este protejat prin JWT scurt + revocare + max_connections.
- Live sau “On-demand”: un singur ffmpeg per stream per LB, pornește la primul request, se oprește după idle.
- Multi-tenant corect: un singur set de tabele, totul “scoped” prin reseller_id/owner_id (NU tabele separate per reseller).
- Docker-first pentru MAIN (reproducibilitate, upgrade/rollback).

3) Componente (servicii)

3.1 MAIN (docker-compose)
- kalyx-api (Go): REST API + endpointuri compatibile Xtream-like
- kalyx-ui (web): UI în engleză (implementarea UI nu este în acest spec)
- kalyx-worker (Go): jobs (health checks, cleanup, compilers, alerts)
- postgres (DB)
- redis (cache/sessions/token revocation/connection leases)
- nginx (servire HLS sau TS, auth_request către agent)
- kalyx-main-agent (Go): control ffmpeg, auth, sessions, metrics
- ffmpeg (rulat controlat de agent; poate fi binar în container sau host)


3.2 LB (docker-compose)
- nginx (servire HLS sau TS, auth_request către agent)
- kalyx-lb-agent (Go): control ffmpeg, auth, sessions, metrics
- ffmpeg (rulat controlat de agent; poate fi binar în container sau host)

4) Date & modele (DB) – Phase 1 core

4.1 Accounts & RBAC
- users:
  - id
  - username
  - password_hash (argon2id/bcrypt)
  - role: ADMIN | RESELLER | SUBRESELLER
  - owner_reseller_id (NULL pt ADMIN; pentru reseller/subreseller)
  - status
  - created_at, last_login_at
- audit_logs:
  - id
  - actor_user_id
  - action (SHOW_PASSWORD, CREATE_LINE, EXTEND_LINE, RESET_PASS, CHANGE_MAX_CONN, DISABLE_LINE, etc.)
  - target_type/target_id
  - ip, user_agent
  - created_at
  - metadata json

4.2 Lines (abonamente)
- lines:
  - id
  - owner_reseller_id (cine deține clientul)
  - username (scurt, user-friendly)
  - password_hash
  - password_enc (AES-GCM/libsodium)
  - enc_version
  - status: ACTIVE | SUSPENDED | EXPIRED
  - expires_at (max 1 an) sau "Never expires"
  - max_connections (default 1)
  - created_at, updated_at
- reguli:
  - orice request (login/playlist/playback) trebuie să verifice: status ACTIVE și now < expires_at

4.3 Playlist key (URL opac pentru playere terțe)
- playlist_keys:
  - id
  - line_id (unique 1:1)
  - key_hash (NU stoca key plaintext)
  - status: ACTIVE | REVOKED
  - created_at, revoked_at
  - last_seen_at, last_seen_ip
- endpoint: GET /p/{playlist_key_plain} -> serverul face hash și caută key_hash

4.4 Nodes, DNS pool & IP pool (Phase 1 minimal, Phase 2 extins)
- lb_nodes:
  - id
  - name
  - public_ip
  - status: ONLINE/OFFLINE
  - last_heartbeat_at
  - capacity_score
  - metadata json
- dns_entries:
  - id
  - hostname
  - lb_node_id
  - weight
  - state: ACTIVE | DRAIN | COOLDOWN | DISABLED
  - cooldown_until
  - last_ok_at
  - fail_count
- ip_pool_entries:
  - id
  - label
  - ip
  - port
  - lb_node_id (optional)
  - weight
  - state: ACTIVE | DRAIN | COOLDOWN | DISABLED
  - cooldown_until
  - metadata json

(Streams/Bouquets/Categories pot fi placeholder în Phase 1; pregătire enum LIVE/VOD/SERIES/RADIO în Phase 2.)

5) Endpointuri (API) – compatibilitate + endpoints interne

5.1 Xtream-like public endpoints (compatibilitate)
- GET /player_api.php?username=U&password=P&action=...
  - MVP: auth + return basic info + categories/streams placeholders
- GET /get.php?username=U&password=P&type=m3u_plus&output=m3u8
  - return M3U standard (linkuri către LB cu JWT)
- GET /xmltv.php?username=U&password=P
  - placeholder (va fi completat ulterior)

5.2 Playlist opac
- GET /p/{playlist_key}
  - validează key_hash, line status, expires_at
  - return M3U fără user/pass
  - linkuri playback către LB cu JWT

5.3 Admin/Reseller API (protejate)
- CRUD lines (create/edit/disable/extend/reset)
- Show password:
  - GET /api/lines/{id}/password (RBAC + audit)
  - decriptează DOAR pe MAIN folosind ENC_KEY din env/secret
  - reseller poate vedea doar liniile lui
- DNS entries management (admin only în MVP; reseller hidden)
- Nodes list (admin read-only)
- Logs (admin all; reseller only own)

6) JWT Playback format (Phase 2)
- Playback URL model:
  https://edgeX/live/{jwt}/{stream_id}.m3u8
- JWT claims (minim):
  - line_id
  - stream_id
  - exp (2–5 minute)
  - lb_id (opțional, pentru a lega tokenul de un LB)
- LB verifică local:
  - semnătura JWT
  - expirarea
  - revocation (Redis)
  - max_connections (Redis leases)

7) Max Connections enforcement (Phase 3)
- Redis keys model:
  - lease:{line_id}:{session_id} -> TTL 90s
- La fiecare request de m3u8/ts:
  - refresh TTL pentru session_id
- Active sessions per line:
  - număr lease keys pentru line_id
- Când depășește max_connections:
  - default behavior: “Block new sessions” (nu kick oldest)

8) On-demand streams pe LB (Phase 2/3)
- LB agent trebuie să:
  - pornească ffmpeg când apare primul request pentru stream
  - mențină last_seen per stream
  - oprească ffmpeg după idle_timeout (default 90s)
  - curețe fișierele rămase (m3u8 + ts)
  - asigure “single instance” per stream (lock)
- Output recomandat:
  - /dev/shm/streams/{stream_id}/ (fallback pe disk)
- Comandă ffmpeg (model):
  - -c copy
  - -f segment
  - -segment_time 10
  - -segment_list_size 6
  - -segment_list_type m3u8
  - -segment_list_flags +live+delete

9) DNS + IP Pool Manager (Phase 1 manual, Phase 4 automat)
- MAIN generează linkuri către LB folosind dns_entries ACTIVE + ip_pool_entries ACTIVE
- Routing:
  - sticky (hash pe line_id) + weighted
  - exclude state != ACTIVE
- UI/admin actions:
  - Set COOLDOWN (x minute)
  - Drain (nu mai aloca useri noi)
  - Disable
  - Add/Update/Delete IP pool entries (cu weight și state)

10) Securitate (obligatoriu din start)

10.1 Firewall & ports
- MAIN:
  - expune public doar 80/443 (sa se poata schimba in UI)
  - SSH doar pe allowlist
  - Postgres/Redis doar local/private network
- LB:
  - expune public doar 80/443 (sa se poata schimba in Main UI)
  - SSH allowlist
  - metrics/internal endpoints neexpuse public

10.2 Anti-scan / anti-bruteforce
- Rate limit pentru:
  - /player_api.php
  - /get.php
  - /p/{key}
- Fail2ban integrat (Nginx/API logs) pentru ban automat la abuzuri.

10.3 Anti-abuse playback
- Nginx:
  - limit_req pentru m3u8/ts
  - limit_conn per IP
  - microcache pentru m3u8 (1–2 sec) dacă nu strică playback
- Block user-agents cunoscute (config list)
- Opțional ASN/country deny (Phase 4)

10.4 Hardening
- strict TLS, disable server_tokens, headers de securitate
- logs JSON structurate (MAIN + LB)
- audit obligatoriu pentru show password / schimbări critice

11) Observabilitate (minim)
- MAIN /metrics (Prometheus)
- LB agent /metrics
- KPI:
  - active_lines
  - expiring_soon_lines
  - active_sessions
  - rejected_sessions
  - running_streams_per_node
  - rate_limit_hits
  - 401/403 spikes

12) Deploy & Git (obligatoriu)
- Repo privat GitHub.
- Dezvoltare local -> commit -> push.
- Deploy pe server:
  - git pull
  - docker compose up -d (build sau pull imagini)
- Secrets:
  - NU în repo
  - .env.example în repo fără valori
  - MAIN: ENC_KEY, JWT_SIGN_KEY, DB_PASSWORD
  - LB: FĂRĂ ENC_KEY

13) Livrare în faze (fără a amesteca UI)
Phase 1 (backend skeleton):
- DB migrations (users, lines, playlist_keys, audit_logs, dns_entries, lb_nodes)
- auth + RBAC + reseller scoping
- create/edit/extend/disable lines
- password_hash + password_enc + show password (audit)
- /p/{key} endpoint + generate playlist basic
- xtream-like endpoints minimale (player_api/get/xmltv placeholders)
- docker-compose MAIN complet

Phase 2 (LB skeleton):
- lb-agent skeleton + nginx auth_request
- JWT playback validation
- on-demand start/stop ffmpeg + idle cleanup
- node heartbeat + nodes list

Phase 3:
- max_connections (Redis leases) pe playback
- revocation lists
- rate limiting + fail2ban baseline

Phase 4:
- DNS + IP pool routing avansat + cooldown policies
- geo/asn blocking (optional)
- streams/bouquets/catalog LIVE/VOD/SERIES/RADIO extindere

14) Faza 3 extinsă - Stream Monitor separat (scalare 800-1200 streamuri/LB)

Obiectiv:
- Separarea monitorizării streamurilor de `kalyx-lb-agent` pentru a păstra auth/playback stabil chiar în caz de restart storm.
- `kalyx-lb-agent` devine control-plane light; noul `kalyx-stream-monitor` devine data-plane pentru health/recovery stream.

14.1 Servicii și responsabilități
- kalyx-lb-agent:
  - auth_request, validare JWT, max_connections, session keepalive, endpointuri interne playback.
  - NU rulează loop-ul heavy de watchdog per-stream.
- kalyx-stream-monitor (nou):
  - rulează managerul de streamuri ffmpeg.
  - execută health checks, clasifică erori, decide restart/switch source/degraded/on_demand.
  - publică metrici runtime stream și evenimente de recovery.

14.2 Contract intern agent <-> monitor
- Agent -> Monitor:
  - desired catalog (streamuri active pe nod, config ffmpeg/watchdog, source overrides).
  - semnale de playback activity per stream (touch / first-hit).
- Monitor -> Agent:
  - runtime snapshot per stream (running/restarting/degraded/offline, last_error, viewer_hint).
  - semnale de decizie (stream blocat temporar, source în cooldown, recommended on_demand).
- Transport:
  - HTTP local + Redis cache/event bus (canal intern, never public).

14.3 Model de stare în Redis (naming orientativ)
- `sm:stream:{id}:state` (running/restarting/degraded/offline)
- `sm:stream:{id}:health` (error buckets, last_ok, last_fail, fail_streak)
- `sm:stream:{id}:budget` (restart budget pe fereastră)
- `sm:stream:{id}:source:{n}:cooldown_until`
- `sm:events:stream-recovery` (list/stream pentru audit + debug)

14.4 Politici de recovery (anti-storm)
- Error-aware backoff:
  - 401/403 => cooldown lung pe sursă (ex. 5-30 min), fără retry agresiv.
  - timeout/refused => backoff progresiv (10s, 30s, 60s, ... max 300s).
  - corrupt packet => toleranță mai mare înainte de restart hard.
- Restart budget per stream:
  - max N restarturi/fereastră (ex. 8/10 min), apoi stare `degraded` sau auto `on_demand`.
- Source failover:
  - comutare pe următoarea sursă eligibilă, cu memorie de cooldown per source.

14.5 Scheduler pentru scară mare
- Worker pool configurabil (ex. 16-64 workers/LB), shard pe `stream_id`.
- Cozi separate:
  - queue health-check
  - queue restart
  - queue source-switch
- Rate limiter per queue pentru a preveni burst simultan pe sute de streamuri.

14.6 Observabilitate nouă
- Metrici obligatorii:
  - `kalyx_stream_monitor_loops_ms`
  - `kalyx_stream_restarts_total{reason=...}`
  - `kalyx_stream_source_switch_total`
  - `kalyx_stream_degraded_total`
  - `kalyx_stream_recovery_queue_depth`
- UI:
  - afișare streamuri cu storm/degraded + motiv + cooldown rămas.

14.7 Rollout sigur (fără downtime)
- Etapa A: shadow mode (`kalyx-stream-monitor` doar citește și loghează decizii, fără acțiuni).
- Etapa B: canary pe un singur LB (feature flag per node).
- Etapa C: extindere graduală pe toate LB-urile.
- Fallback instant:
  - flag pentru revenire la watchdog-ul existent în `kalyx-lb-agent`.

REGULĂ FINALĂ:
- Acest fișier descrie DOAR arhitectura, API, DB, security și deploy.
- UI/Design se descriu într-un fișier separat (DESIGN.md).
- Adauga intr-un Done.md lucrurile deja facute, unde sa stii ce sa construit deja.
- Adauga intr-un ToDo.md toti pasii care mai trebuie facuti dupa fiecare push pe git.