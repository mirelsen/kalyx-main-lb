# UI_SPEC.md – Specificatie implementare UI Kalyx

## 1. Obiectiv

Definirea unei interfete admin/reseller pentru Kalyx cu stil si flux apropiat de panelul de referinta, dar cu mapare stricta pe arhitectura si endpoint-urile Kalyx.

## 2. Principii UI

- Layout principal: `top navbar` fix + zona continut.
- Tema: dark, accent cyan/albastru pentru elemente active.
- Liste operationale dense, cu toolbar standard (`search`, `filters`, `show`, `actions`).
- Formuri mari in wizard pe taburi (`Details`, `Advanced`, `Restrictions`, `Servers`, etc.).
- Actiuni sensibile cu confirmare explicita si feedback vizual.

## 3. Roluri si acces

- `ADMIN`: acces complet la toate modulele.
- `RESELLER`: acces doar la date scoped pe owner.
- `SUBRESELLER`: acces scoped si set restrans de actiuni.

Regula obligatorie: meniul si actiunile din pagini se filtreaza dupa rol, nu doar la nivel de API.

## 4. Structura navigare Kalyx

- `Dashboard`
- `Lines`
- `Infrastructure`
- `Streams`
- `Bouquets`
- `Logs`
- `Tools`
- `Security`
- `Settings`

In `Infrastructure`:
- `Nodes`
- `DNS Pool`
- `IP Pool`
- `Migrations`

## 5. Rute UI (frontend)

- `/login`
- `/dashboard`
- `/lines`
- `/lines/new`
- `/lines/:id`
- `/infrastructure/nodes`
- `/infrastructure/dns-pool`
- `/infrastructure/ip-pool`
- `/infrastructure/migrations`
- `/admin/revocations`
- `/streams`
- `/bouquets`
- `/logs`
- `/settings`

## 6. Pagini MVP (faza 1)

### 6.1 Dashboard

- KPI cards: linii active, sesiuni active, noduri online/offline, revocari recente.
- Tabel scurt cu activitate recenta.
- Refresh manual + auto-refresh optional.

### 6.2 Lines

- Listare cu coloane: `username`, `status`, `expires_at`, `max_connections`, `owner`.
- Actiuni pe rand: `Edit`, `Extend`, `Disable`, `Show Password`.
- Filtre: text search, status, owner, expirare.
- Create/Edit in wizard.

### 6.3 IP Pool

- Listare cu: `label`, `ip`, `port`, `state`, `weight`, `lb_node_id`, `cooldown_until`.
- Actiuni: create, patch state/weight/metadata.
- State badges: `ACTIVE`, `DRAIN`, `COOLDOWN`, `DISABLED`.

### 6.4 Revocations

- Formular pentru revocare (`jti` sau token hash + `ttl`).
- Istoric recent revocari (daca endpoint-ul de listare va fi adaugat ulterior).

### 6.5 Nodes

- Listare read-only: `node_name`, `public_ip`, `status`, `last_heartbeat`.

### 6.6 Migrations

- Listare istoric migrari din `schema_migrations`.

## 7. Mapare API existenta

- `GET /api/lines`
- `POST /api/lines`
- `PATCH /api/lines/{id}`
- `POST /api/lines/{id}/extend`
- `GET /api/lines/{id}/password`
- `GET /api/admin/ip-pool`
- `POST /api/admin/ip-pool`
- `PATCH /api/admin/ip-pool/{id}`
- `POST /api/admin/revocations`
- `GET /api/admin/migrations`

## 8. Componente reutilizabile

- `AppShellTopNav`
- `PageHeader`
- `FilterBar`
- `DataTable`
- `StatusBadge`
- `ConfirmModal`
- `ToastStack`
- `WizardForm`
- `JsonEditorField` (pentru metadata unde e util)

## 9. Stari UI standard

- `loading`: skeleton sau spinner contextual.
- `empty`: mesaj clar + CTA.
- `error`: mesaj explicit + retry.
- `success`: toast non-blocking.

## 10. Reguli UX pentru actiuni sensibile

- `Show Password`: afisare doar la click explicit, plus mesaj de audit.
- `Disable Line`: confirmare cu text clar despre impact.
- `Revocation`: confirmare inainte de submit.
- `State change IP Pool`: confirmare pentru tranzitii catre `DISABLED` sau `DRAIN`.

## 11. Non-functional pentru UI

- Limbaj UI: engleza.
- Fara termeni de branding extern in interfata.
- Responsive minim pentru 1366px+, degradare controlata pe ecrane mici.
- Timp tintit pentru pagina de lista: first render sub 1.5s pe date medii.

## 12. Plan implementare

### Faza A

- Shell, auth, dashboard, lines, ip pool, migrations, revocations.

### Faza B

- nodes, dns pool, logs, setari extinse.

### Faza C

- polish vizual, consistenta componentelor, optimizari UX.

## 13. Criterii de acceptanta MVP

- Login functional si redirect pe dashboard.
- Rolurile controleaza vizibilitatea meniului.
- CRUD de baza pentru `Lines` functional.
- Management `IP Pool` functional.
- Istoric migrari vizibil.
- Revocari functionale din UI.
- Erorile API sunt afisate clar in UI.
