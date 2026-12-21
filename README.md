# Kalyx

Ghid simplu de instalare pentru:
- un server nou **MAIN** (panel/control plane)
- un server nou **LB** (delivery node)

Scris pentru cineva care pornește de la zero, cu pași clari și comenzi copy/paste.

---

## 1) Ce este MAIN și ce este LB

- **MAIN**: UI, API, DB, Redis, orchestrare, administrare și delivery local (`lb-agent`, `ffmpeg`, `stream-monitor`).
- **LB**: nod de delivery separat, dacă vrei să scoți streamurile de pe MAIN.

Pe scurt: MAIN controlează și poate livra streamuri. LB-urile rămân opționale.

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

## 3) Pregătire server nou-nouț (obligatoriu)

Dacă serverul MAIN este proaspăt instalat și nu are uneltele de bază, rulează întâi:

```bash
sudo apt update
sudo apt install -y git curl ca-certificates openssh-client
```

Dacă ești deja root (`sudo -i`), poți rula fără `sudo`:

```bash
apt update
apt install -y git curl ca-certificates openssh-client
```

Verificare rapidă:

```bash
git --version
ssh -V
```

---

## 4) Deploy keys GitHub (obligatoriu pentru MAIN)

Pentru că repo-ul este privat, acest pas este obligatoriu pe serverul MAIN.
Pe LB este necesar doar dacă faci instalare/mentenanță manuală direct din Git pe acel LB (fallback).

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t ed25519 -C "kalyx@$(hostname)" -f ~/.ssh/id_ed25519 -N ""
cat ~/.ssh/id_ed25519.pub
```

Adaugă cheia în GitHub (pentru începători, pas cu pas):
1. Intră în repository-ul privat din GitHub.
2. Mergi la `Settings`.
3. În meniul din stânga: `Security -> Deploy keys`.
4. Click `Add deploy key`.
5. La titlu pune ceva clar, de exemplu: `main-server-1` sau `lb-server-1`.
6. La key lipește conținutul din `id_ed25519.pub`.
7. Bifează `Allow write access` (important pentru update flow).
8. Salvează.

Notă practică:
- Dacă LB-urile sunt instalate și updatate din UI (flow normal Kalyx), nu trebuie să adaugi deploy key nou pentru fiecare LB.
- UI face sync de surse/bundle din MAIN către LB prin SSH.
- Deploy key pe LB devine necesar doar pentru scenarii manuale (ex: `git pull` direct pe LB).

Test pe server (verifică accesul la repo):

```bash
ssh -T git@github.com || true
git ls-remote git@github.com:mirelsen/kalyx.git
```

---

## 5) Instalare MAIN nou (pas-cu-pas)

### Pasul 1 - Login pe server și clone

```bash
sudo -i
cd /root
git clone git@github.com:mirelsen/kalyx.git
cd kalyx
```

Repo-ul este privat: dacă SSH nu este configurat pe server, urmează întâi secțiunea `4) Deploy keys GitHub`.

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

## 6) Instalare LB nou (RECOMANDAT: din UI)

Metoda recomandată este direct din UI MAIN (nu manual pe server).

### Ce îți trebuie pentru un LB nou

- IP public LB
- acces SSH pe LB
- user SSH (de regulă `root`)
- **parola de root folosită prima dată** (exact cum ai menționat)
- port SSH (de regulă `22`)
- domeniu LB (ex: `lb1.exemplu.com`) dacă vrei SSL Let's Encrypt

### Pași în UI

1. Intră în MAIN UI la secțiunea de infrastructură/noduri LB.
2. Adaugă serverul LB cu datele SSH:
   - host/IP
   - user (`root`)
   - parola
   - port SSH
3. Completează datele de LB (nume nod, LB ID, domeniu public, SSL dacă dorești).
4. Pornește jobul de update/deploy LB din UI.
5. Așteaptă finalizarea jobului și verifică status `ONLINE`.

### Verificare rapidă după deploy LB (opțional, pe serverul LB)

```bash
cd /root/kalyx
docker compose -f docker-compose.lb.yml ps
curl -s http://localhost:8093/healthz
```

Trebuie să vezi containerele `Up` și `stream-monitor` healthy.

### Notă importantă

- Da, în flow-ul UI ai nevoie practic de credentialele SSH (parola root la primul setup).
- După primul deploy, update-urile uzuale de LB le poți porni direct din UI, fără instalare manuală.
- `JWT_SIGN_KEY` și `INTERNAL_API_TOKEN` sunt gestionate de flow-ul de update LB din UI (nu trebuie introduse manual dacă folosești metoda UI).

### Fallback: instalare LB manuală (doar dacă UI nu e disponibil)

Dacă ai nevoie de recovery manual, poți folosi `scripts/install.sh` în mod `LB` (vezi `DEPLOY.md`).

---

## 7) Conectare și validare LB în panel

După ce jobul de deploy LB s-a terminat:
- intră în UI MAIN (`Infrastructure/Servers` sau secțiunea de noduri LB)
- verifică că LB apare `ONLINE` pe heartbeat

Dacă nu apare:
1. verifică DNS-ul LB și MAIN
2. verifică `MAIN_HEARTBEAT_URL` din `.env` pe LB
3. verifică tokenul intern să fie identic cu MAIN

---

## 8) Update ulterior (MAIN / LB)

### Update MAIN

```bash
cd /root/kalyx && git pull --ff-only origin main && bash scripts/reconcile.sh
```

### Update LB (recomandat din UI)

- folosește același flow de update LB din UI
- urmărește logul jobului până la `UPDATE_OK`

### Update LB manual (fallback)

```bash
cd /root/kalyx && git pull --ff-only origin main && bash scripts/reconcile.sh
```

În practică, pentru operare normală folosește update din UI.

---

## 9) Comenzi rapide de diagnostic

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

## 10) Structură proiect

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

## 11) Notă de securitate

- Nu publica niciodată fișierul `.env`.
- Nu expune `DB_PASSWORD`, `JWT_SIGN_KEY`, `INTERNAL_API_TOKEN`.
- Schimbă parolele default imediat după instalare.
- Folosește HTTPS și DNS valid în producție.
