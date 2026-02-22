# UI.md – Rezumat UI/UX (analiză panel de referință)

> Documentul descrie strict structură, layout și pattern-uri de interfață.
> Nu include date concrete din video.
> Analiza a fost refăcută cap-coadă pe toată durata clipului (aprox. 11m40s), cu eșantionare densă și revizie pe cadre de tranziție.

## 1) Concluzie rapidă

- Panelul de referință folosește un layout de tip **top navigation bar + content area** (fără sidebar clasic).
- Stilul este **dark theme**, cu accent cyan/albastru pentru elementele active.
- Fluxul e orientat pe **operare rapidă în tabele** + **wizard-uri pe taburi** pentru create/edit.
- Pentru Kalyx, putem replica aproape 1:1 structura de navigare și ordinea modulelor, apoi mapăm incremental pe API-ul existent.

## 2) Structură globală de layout

- **Header fix (single row):**
  - logo stânga;
  - meniu principal orizontal (dropdown pe module);
  - zona user/info/status dreapta.
- **Zona de lucru centrală:**
  - titlu pagină;
  - toolbar contextual (search, filtre, auto-refresh, butoane create/import/back);
  - conținut principal (cards/tables/forms).
- **Footer simplu** (informativ).

## 3) Ordinea meniurilor (pattern de referință)

Ordinea observată este stabilă, orientată operațional:

1. Dashboard
2. Servers
3. Resellers
4. Users
5. VOD
6. Streams
7. Bouquets
8. Logs
9. Tools
10. Security
11. Chat

## 3.1) Meniuri/submeniuri confirmate din parcurs complet

### Top-level confirmate

- `Dashboard`
- `Servers`
- `Resellers`
- `Users`
- `VOD`
- `Streams`
- `Bouquets`
- `Logs`
- `Tools`
- `Security`
- `Chat`

### Dropdown-uri confirmate clar

- **`Streams`**
  - `Add Stream`
  - `Manage Streams`
  - `Create Template`
  - `Add Template Stream`
  - `Manage Template Streams`

- **`Logs`**
  - `AntiScan Logs`
  - `AntiDDoS Panel Log`
  - `AntiDDoS Streams Log`
  - `Panel Logs`
  - `Login Logs`
  - `Activity Logs`
  - `Credit Logs`
  - `Client Logs`
  - `Reseller Logs`
  - `Stream Logs`
  - `MAG Event Logs`

- **`Tools`**
  - `Mass Edit Users`
  - `Mass Edit Streams`
  - `Mass Edit Movies`
  - `Mass Edit Series`
  - `Mass Edit Episodes`
  - `Mass Edit Stations`
  - `Mass Delete`
  - `Fingerprint`
  - `Stream Tools`
  - `Import Movies`
  - `Import Streams`
  - `Manage Logs`

- **`Security`**
  - `Shield Firewall`
  - `Access Code Panel`
  - `IPtables`
  - `Watchdog`
  - `Blocked IPs`
  - `Blocked ISPs`
  - `Blocked User Agents`
  - `Line IP Usage`

### Ecrane/module parcurse în clip (confirmate)

- **Servers/monitorizare:** live connections, server overview cards, process-like monitors.
- **Resellers:** statistici reseller, liste/tabele de reselleri.
- **Users:** listă utilizatori, add/edit user wizard, taburi restrictions/bouquets.
- **VOD:** add movie, import movies, edit movie, episoade.
- **Streams:** listă streamuri, add stream wizard, template-uri, import M3U.
- **Bouquets:** ordine bouquet/channel, categorii, pachete, grupuri.
- **Logs:** panel/login/reseller/stream logs.
- **Tools/Security:** mass edit/delete, watchdog, anti-abuse.
- **Settings:** taburi de configurare multiple (general/panel/security/reseller/ISP/streaming/MAG/backup/SFTP backup).

### Recomandare Kalyx (echivalent funcțional)

- Păstrăm aceeași ordine vizuală, dar mapăm pe modulele Kalyx:
  - `Dashboard`
  - `Infrastructure` (Nodes, DNS Pool, IP Pool)
  - `Resellers`
  - `Lines/Users`
  - `Streams/Catalog`
  - `Bouquets`
  - `Logs & Audit`
  - `Tools`
  - `Security`
  - `Support/Chat`

## 4) Pattern-uri UI observate

### 4.1 Dashboard
- Grid de carduri pe noduri/servere.
- Fiecare card are KPI compacte (status, utilizare, conexiuni, output, uptime etc.).
- Acțiuni rapide în card (start/stop/kill-like actions).

### 4.2 Liste operaționale
- Tabele dense, multi-coloană.
- Toolbar cu:
  - search text;
  - filtre dropdown;
  - control de paginare/entries;
  - butoane acțiuni rapide.
- Celule cu status badge (verde/neutral/etc.), acțiuni per rând prin icon buttons.

### 4.3 Formuri tip wizard
- Create/Edit sunt multi-step pe taburi:
  - `Details`, `Advanced`, `Restrictions`, `Bouquets`, `Servers` (sau echivalent context).
- Navigație între pași prin `Previous / Next`.
- Pentru selecții mari (ex. bouquets), pattern dual-list: `available` vs `selected`.

### 4.4 Pagini de configurare
- Settings organizat pe taburi funcționale.
- Formuri cu câmpuri compacte, butoane `Test` + `Save`.
- Zone dedicate pentru backup/streaming/security/profile-like params.

### 4.5 Secțiuni Security/Tools
- Paginile sunt în principal tabele + filtre + acțiuni.
- Tools conține operații bulk/mass edit/delete/order/reindex/rebuild etc.

## 5) Principii de replicare în Kalyx (ce păstrăm identic)

- **Top-menu orizontal cu dropdown-uri** (nu schimbăm paradigma).
- **Dark theme + accent cyan** pentru active/focus.
- **Toolbar uniform** pe toate listele (`Search`, `Filters`, `Show`, `Actions`).
- **Tabele dense** cu acțiuni pe rând și status badge.
- **Wizard pe taburi** pentru create/edit entități mari (lines, streams, pool entries).

## 6) Adaptare la Kalyx (ce ajustăm)

- Terminologie/branding: exclusiv `Kalyx` (fără branding direct IPTV în UI).
- RBAC/scoping:
  - Admin vede tot;
  - Reseller/Subreseller doar date scoped.
- Module minime în MVP UI:
  - Dashboard
  - Lines (CRUD + extend + show password)
  - IP Pool
  - DNS Pool
  - Nodes
  - Revocations
  - Migrations history
  - Logs/Audit
- Datele din carduri/tabele se leagă strict la API-urile Kalyx existente.

## 7) Propunere de implementare UI în etape

### Etapa A (MVP administrare)
- Auth + shell layout (header/menu/content).
- Dashboard simplu cu carduri KPI.
- Lines list/create/edit/extend/disable/show password.
- IP Pool list/create/edit.
- Revocations + Migrations history.

### Etapa B (infrastructure screens)
- DNS Pool manager.
- Nodes list + heartbeat status.
- Logs & audit viewer.

### Etapa C (polish)
- Uniformizare componente (table, filter bar, badges, modal confirm).
- UX actions (toasts, loading states, empty states, retries).
- Fine tuning pe responsive.

## 8) Checklist validare înainte de implementare

- [ ] Confirmăm că păstrăm top-menu orizontal (fără sidebar).
- [ ] Confirmăm ordinea finală a modulelor în Kalyx.
- [ ] Confirmăm setul de carduri KPI din dashboard MVP.
- [ ] Confirmăm ce acțiuni apar ca icon buttons pe fiecare tabel.
- [ ] Confirmăm taburile wizard pentru `Lines` și `Streams`.

---

Acest document poate fi folosit ca specificație inițială pentru implementarea UI Kalyx „asemănător panelului de referință”, fără a replica date sau conținut sensibil.
