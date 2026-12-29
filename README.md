# Navi

One zoomable map for habits, tasks, workouts, time, calendar, goals and notes,
used where it lies: a checklist on the map is ticked on the map. It messages you
on Telegram with buttons to answer, syncs both ways with Apple Calendar, and
Claude can read and change all of it.

One person, one server, one binary, one SQLite file. Nothing in it needs an AI
model to work.

## Run it here

Needs Go 1.25 and Node 22.

```bash
cd web && npm ci && npm run build && cd ..
```

```bash
CONFIG_DIR=./config DATA_DIR=./data HTTP_ADDR=127.0.0.1:8000 DEFAULT_TZ=America/Toronto go run ./cmd/navi
```

Open <http://127.0.0.1:8000>. There is no login: keep it on this address, or put
it behind [Cloudflare Access](ops/cloudflared-ingress.md).

## Put it on the server

Copy `.env.example` to `.env`, fill it in, then:

```bash
docker compose up -d --build
```

An existing Navi database is upgraded on first start: reminders become habits on
the map with their history, and goals come along. Keep a copy of `data/navi.db`
from before.

| To get | Set |
|---|---|
| Messages on your phone | `NOTIFY_TRANSPORT=telegram`, `TELEGRAM_SERVICE_TOKEN`, and [telegram-service](https://github.com/apalecz2/telegram-service) running beside it |
| Apple Calendar | `CALDAV_USERNAME` (Apple ID), `CALDAV_PASSWORD` (app-specific), and a calendar named Navi |
| Claude on the web and phone | `PUBLIC_URL`, then Settings in the app shows what to paste |
| Metrics and alerts | nothing here: [server-monitoring](https://github.com/apalecz2/server-monitoring) reads `/metrics` |
| The old chat companion | `COMPANION=on` and a model key |

## Work on it

```bash
cd web && npm run dev
```

serves the app with live reload against a server on port 8000.

| Check | Command |
|---|---|
| Rules, sync, messages, API, MCP | `go test ./...` |
| Browser code | `npm run unit` in `web/` |
| Journeys in a real browser on a real server | `npm run e2e` in `web/` |
| The older scheduling and companion checks | `go run ./cmd/naviseed` |

`internal/workspace` holds the rules. The app (`internal/wsapi`), Claude
(`internal/mcpserver`), Telegram (`internal/coach`) and calendar sync
(`internal/calsync`) all go through it, so none can do what another may not.
More in [docs](docs/README.md).
