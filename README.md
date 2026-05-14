# Kalyx

Ghid simplu de instalare pentru:
- un server nou **MAIN** (panel/control plane)
- un server nou **LB** (delivery node)

Scris pentru cineva care pornește de la zero, cu pași clari și comenzi copy/paste.

---

## 1) Ce este MAIN și ce este LB

- **MAIN**: UI, API, DB, Redis, orchestrare, administrare.
- **LB**: nod de delivery care rulează `lb-agent`, `nginx`, `stream-monitor`, `ffmpeg`.

Pe scurt: MAIN controlează, LB livrează streamurile.

---

## 2) Cerințe minime

### Pentru MAIN
- Ubuntu/Debian x64
- minim 4 vCPU, 8 GB RAM, SSD
- DNS public (ex: `panel.exemplu.com`)
- porturi deschise: `80`, `443`, `8443`

### Pentru fiecare LB
- Ubuntu/Debian x64
- minim 4 vCPU, 8 GB RAM (mai mult pentru multe streamuri)
- DNS public (ex: `lb1.exemplu.com`)
- porturi deschise: `80`, `443` (și stream HTTP/HTTPS după configurație)

---

## 3) Instalare MAIN nou (pas-cu-pas)

### Pasul 1 - Login pe server și clone

```bash
sudo -i
cd /root
git clone https://github.com/mirelsen/kalyx.git
cd kalyx
```

Dacă repo-ul este privat și clone-ul nu merge, vezi secțiunea „SSH GitHub (repo privat)” de mai jos.

### Pasul 2 - Rulează installerul interactiv

```bash
chmod +x scripts/install.sh
./scripts/install.sh
```

La întrebări:
- alege `MAIN`
- completează `PUBLIC_DOMAIN` cu domeniul MAIN (ex: `panel.exemplu.com`)
- setează utilizator/parolă admin
- lasă scriptul să genereze secrete dacă nu ai unele deja
- dacă întreabă, poți accepta instalarea Docker/Compose automat

### Pasul 3 - Verificare MAIN

```bash
cd /root/kalyx
docker compose ps
curl -s http://localhost/healthz
```

Trebuie să vezi containerele `Up` și `healthz` cu status `ok`.

În browser:
- `https://<PUBLIC_DOMAIN>:8443`
- te loghezi cu adminul setat la instalare

---

## 4) Instalare LB nou (pas-cu-pas)

> IMPORTANT: LB trebuie să folosească aceleași secrete ca MAIN pentru `JWT_SIGN_KEY` și `INTERNAL_API_TOKEN`.

### Pasul 1 - Pregătește valorile din MAIN

Pe serverul MAIN:

```bash
cd /root/kalyx
grep -E "^(JWT_SIGN_KEY|INTERNAL_API_TOKEN)=" .env
```

Păstrează valorile (le vei introduce pe LB).

Ai nevoie și de URL heartbeat către MAIN:
- exemplu: `https://panel.exemplu.com:8443/api/internal/nodes/heartbeat`

### Pasul 2 - Instalează LB

Pe serverul LB:

```bash
sudo -i
cd /root
git clone https://github.com/mirelsen/kalyx.git
cd kalyx
chmod +x scripts/install.sh
./scripts/install.sh
```

La întrebări:
- alege `LB`
- `LB_NODE_NAME`: ex `LB-1`
- `LB_PUBLIC_IP`: IP-ul public al LB-ului
- `LB_ID`: ID unic (ex `lb-1` sau ce folosești în panel)
- `PUBLIC_DOMAIN`: DNS-ul LB (ex `lb1.exemplu.com`)
- `MAIN_HEARTBEAT_URL`: URL-ul MAIN heartbeat
- `JWT_SIGN_KEY`: **același** ca pe MAIN
- `INTERNAL_API_TOKEN`: **același** ca pe MAIN

### Pasul 3 - Verificare LB

```bash
cd /root/kalyx
docker compose -f docker-compose.lb.yml ps
curl -s http://localhost:8093/healthz
```

Trebuie să vezi containerele `Up` și `stream-monitor` healthy.

---

## 5) Conectare LB în panel

După ce LB este pornit:
- intră în UI MAIN (`Infrastructure/Servers` sau secțiunea de noduri LB)
- verifică că LB apare `ONLINE` pe heartbeat

Dacă nu apare:
1. verifică DNS-ul LB și MAIN
2. verifică `MAIN_HEARTBEAT_URL` din `.env` pe LB
3. verifică tokenul intern să fie identic cu MAIN

---

## 6) Update ulterior (MAIN / LB)

### Update MAIN

```bash
cd /root/kalyx && git pull --ff-only origin main && bash scripts/reconcile.sh
```

### Update LB manual

```bash
cd /root/kalyx && git pull --ff-only origin main && bash scripts/reconcile.sh
```

sau din UI, dacă folosești joburile de update pe LB.

---

## 7) Comenzi rapide de diagnostic

### MAIN

```bash
cd /root/kalyx
docker compose ps
docker compose logs --tail=100 kalyx-api
```

### LB

```bash
cd /root/kalyx
docker compose -f docker-compose.lb.yml ps
docker compose -f docker-compose.lb.yml logs --tail=100 kalyx-lb-agent
docker compose -f docker-compose.lb.yml logs --tail=100 kalyx-stream-monitor
```

---

## 8) SSH GitHub (repo privat)

Dacă repo-ul e privat:

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t ed25519 -C "kalyx@$(hostname)" -f ~/.ssh/id_ed25519 -N ""
cat ~/.ssh/id_ed25519.pub
```

Adaugă cheia în GitHub:
- `Settings -> SSH and GPG keys -> New SSH key`

Test:

```bash
ssh -T git@github.com
```

---

## 9) Structură proiect

- `cmd/api` - API public + endpointuri compatibilitate
- `cmd/worker` - worker
- `cmd/main-agent` - main-agent
- `cmd/lb-agent` - agent LB
- `cmd/stream-monitor` - monitor dedicat pentru recovery/watchdog pass
- `internal/api` - handlers/routing
- `internal/config` - config din env
- `db/migrations` - migrații SQL
- `deploy/nginx` - config nginx MAIN
- `docker-compose.lb.yml` - stack LB

---

## 10) Notă de securitate

- Nu publica niciodată fișierul `.env`.
- Nu expune `DB_PASSWORD`, `JWT_SIGN_KEY`, `INTERNAL_API_TOKEN`.
- Schimbă parolele default imediat după instalare.
- Folosește HTTPS și DNS valid în producție.
