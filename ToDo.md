# ToDo - Kalyx

## Phase 1 - Backend Skeleton

- [x] Initializare structură repository backend (api/worker/agent, db, deploy)
- [x] Definire tasklist inițial bazat pe `Arhitectura.md`
- [x] Setup `docker-compose` pentru MAIN (api, worker, main-agent, postgres, redis, nginx)
- [x] Adăugare `.env.example` cu secretele necesare (fără valori reale)
- [x] Definire migrații DB pentru tabelele core: `users`, `lines`, `playlist_keys`, `audit_logs`, `dns_entries`, `lb_nodes`
- [x] API skeleton (Go): healthcheck + routing de bază
- [x] Implementare auth intern (placeholder) + middleware RBAC (ADMIN/RESELLER/SUBRESELLER)
- [x] Implementare reseller scoping (placeholder service layer)
- [x] CRUD minim pentru `lines` (create/edit/extend/disable)
- [x] Implementare `show password` endpoint cu audit (`GET /api/lines/{id}/password`)
- [x] Implementare endpoint opac playlist: `GET /p/{playlist_key}` (MVP)
- [x] Implementare endpointuri Xtream-like minimale:
  - [x] `GET /player_api.php`
  - [x] `GET /get.php`
  - [x] `GET /xmltv.php`
- [x] Worker skeleton pentru cleanup/health jobs
- [x] Main-agent skeleton pentru auth/control plane hooks
- [x] Nginx config skeleton (public + `auth_request` pregătit pentru faze următoare)
- [x] Logging structurat + endpoint `/metrics` minim
- [x] Actualizare `Done.md` după fiecare milestone

## Următorii pași imediați

- [x] Implementare auth real din tabela `users` (în loc de header-based placeholder) - Basic Auth + bootstrap admin
- [x] Restricții stricte ownership pe `GET /api/lines/{id}/password`, `PATCH`, `DELETE`
- [x] Endpoint `extend line` dedicat + reguli max 1 an / trial 24h
- [x] Hardening minim pe endpointurile publice (rate-limit baseline în nginx)

## Phase 2 - LB Skeleton

- [x] Structură `lb-agent` (Go) + Dockerfile dedicat
- [x] `docker-compose.lb.yml` (nginx + lb-agent + ffmpeg placeholder)
- [x] Nginx LB config cu `auth_request` către lb-agent
- [x] JWT playback validation în lb-agent
- [x] on-demand start/stop ffmpeg + idle cleanup (skeleton stream-manager, fără proces ffmpeg real)
- [x] node heartbeat către MAIN

## Next

- [x] Pornire/oprire proces `ffmpeg` real per stream (single-instance lock)
- [x] Curățare fișiere segment (`m3u8`/`ts`) la stop
- [x] JWT claims stricte (`line_id`, `stream_id`) + revocation placeholder

## Phase 3 - Playback Control

- [x] Max connections enforcement cu Redis lease TTL 90s
- [x] Revocation check real din Redis (`jti` / token hash)
- [x] Endpoint intern LB pentru adăugare revocări în Redis
- [x] Revocation management din MAIN API (admin endpoint dedicat)
- [x] Telemetrie extinsă: `active_sessions` per line/node

## Următorul val

- [x] Endpoint MAIN pentru generare JWT playback (`line_id`, `stream_id`, `exp`, `lb_id`, `max_connections`) - integrat în generarea M3U
- [x] Înlocuire linkuri placeholder din M3U cu URL-uri playback reale semnate
- [x] Implementare DNS pool routing sticky + weighted pentru generarea linkurilor
- [x] Adăugare model și management pentru IP Pool (DB + API admin)
- [x] Extindere routing playback la DNS + IP pool (sticky + weighted)
- [x] Migrator DB la startup API (`schema_migrations` + aplicare fișiere SQL ordonate)
- [x] Endpoint admin pentru migration history (`GET /api/admin/migrations`)
- [x] Installer interactiv RO/EN cu DNS + SSL Let's Encrypt + porturi stream configurabile
- [x] Installer poate instala automat Docker/Compose când lipsesc (apt-based)

## Faza 3 extinsă - Stream Monitor separat

- [ ] Creează serviciu nou `kalyx-stream-monitor` (Go) în `cmd/stream-monitor`.
- [ ] Mută logica watchdog/recovery din `kalyx-lb-agent` în `kalyx-stream-monitor`.
- [ ] Definește contract intern `agent <-> monitor` pentru desired catalog și runtime snapshot.
- [ ] Adaugă cache/event bus Redis pentru stări stream (`state`, `health`, `restart_budget`, `source_cooldown`).
- [ ] Implementează `shadow mode` (monitor doar observă și loghează decizii).
- [ ] Implementează clasificare erori (`403`, timeout/refused, corrupt packet) cu backoff diferențiat.
- [ ] Adaugă restart budget per stream/fereastră și stare `degraded`.
- [ ] Adaugă auto-switch `online -> on_demand` pentru streamuri cu storm persistent (feature-flag).
- [ ] Introdu worker pool + queue-uri separate (health-check / restart / source-switch) cu limitare concurență.
- [ ] Expune metrici monitor dedicate (`restarts_total`, `degraded_total`, `queue_depth`, `loop_ms`).
- [ ] Adaugă endpoint intern pentru runtime stream snapshot consumat de MAIN/API.
- [ ] Actualizează `docker-compose.lb.yml` pentru rulare `kalyx-stream-monitor`.
- [ ] Adaugă feature flags:
  - [ ] `STREAM_MONITOR_ENABLED`
  - [ ] `STREAM_MONITOR_SHADOW_MODE`
  - [ ] `STREAM_MONITOR_CANARY_LB_IDS`
- [ ] Canary rollout pe 1 LB, apoi rollout gradual pe toate LB-urile.
- [ ] Documentează fallback rapid la watchdog legacy din agent.
