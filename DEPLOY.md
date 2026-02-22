# Deploy Rapid - Kalyx

## 1) Clone pe server

```bash
git clone https://github.com/mirelsen/kalyx.git
cd kalyx
```

## 2) Ruleaza installerul interactiv

```bash
chmod +x scripts/install.sh
./scripts/install.sh
```

Scriptul:
- intreaba daca instalezi `MAIN` sau `LB`
- intreaba limba `RO/EN`
- daca lipseste Docker, poate instala automat dependintele necesare (Ubuntu/Debian)
- genereaza `.env` interactiv
- poate genera automat parole/secrete sigure
- cere DNS/domain public si porturile de stream (HTTP/HTTPS)
- poate instala automat certificat SSL Let's Encrypt (standalone)
- poate porni direct stackul Docker potrivit
- la final salveaza un raport cu tot `.env` in `/root/kalyx_install_<mode>_<timestamp>.txt` (fallback `$HOME`)

## 3) Comenzi manuale (optional)

MAIN:
```bash
docker compose up -d --build
```

LB:
```bash
docker compose -f docker-compose.lb.yml up -d --build
```

## 4) Verificare rapida

- MAIN health:
```bash
curl -s http://localhost/healthz
```

- LB metrics:
```bash
curl -s http://localhost:8081/metrics
```

## 5) Update ulterior

MAIN (stabil, regenereaza automat Nginx din `.env` + SSL):
```bash
git pull && bash scripts/reconcile-main.sh
```

LB:
```bash
git pull && docker compose -f docker-compose.lb.yml up -d --build
```
