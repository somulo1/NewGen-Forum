# Newgen Hub

An enterprise workspace: community wall, forums and private chats, calls and meetings, communications (memos, announcements,
newsletters, job posts), tickets, projects, calendar, files and secure share, approvals, roles and rights, organization structure,
and a security and audit centre. Messages, posts, notes and files are end-to-end encrypted: the server stores ciphertext.

- [frontend/](frontend/) — Nuxt 3 single-page app. `cd frontend && npm install && npm run dev`
- [backend/](backend/) — Go services (api, calls, worker). See [backend/README.md](backend/README.md)
- [call-management/callcenter/](call-management/callcenter/) — the call centre service and its telephony configs

**Everything from Docker images** (Linux): `docker/up.sh` builds and starts Postgres, Redis, the api, calls, the call centre,
the web app and the local telephony (Kamailio, rtpengine, Asterisk), then opens nothing to the network but the audio ports.
Open http://localhost:3000. Secrets are made once in `.env.docker` (never committed); `docker/up.sh down` stops it, data stays
in Docker volumes. The Docker stack has its own database: `docker/up.sh import` copies in the accounts, data, files and keys
of the `./dev.sh` setup (and the api reads mail and seed settings from `backend/.env`). **Without Docker:** `./dev.sh`.

**Phone menus:** each organisation starts with a main menu, an Accounts sub-menu, three queues and the standard prompts
(Call center > Routing). An offline voice (`call-management/callcenter/deploy/voice`, Piper, 127.0.0.1:8097) reads them;
Asterisk fetches the audio over signed links from 127.0.0.1:8098. Callers with nobody to answer leave a message, saved
encrypted when they press #. Agents dial `0` (Call in as a customer) to hear the menu as a customer does.

## How it fits together

```mermaid
flowchart LR
  subgraph Browser["Browser (Nuxt 3 SPA, frontend/)"]
    UI["Pages and sections (Vue)"]
    Logic["HubLogic: state + view steps (logic/)"]
    Sync["Server sync (logic/server): boot, lazy widget loading, catch-up after reconnect"]
    Crypto["Device keys, E2EE seal/open, vault (logic/server/e2ee.js, vault.js)"]
    UI --> Logic --> Sync --> Crypto
  end

  subgraph Backend["Go services (backend/)"]
    API["cmd/api: HTTP + WebSocket API<br/>auth, chat, comms, files, tickets, projects,<br/>roles, org, security, settings, approvals"]
    Calls["cmd/calls: voice and video signaling<br/>(no database)"]
    Worker["cmd/worker: ticket timing sweeps,<br/>file erasure, expired moments (00:02 daily),<br/>integrity scan, organization deletion"]
    Tools["cmd/migrate, bootstrap, integrity"]
  end

  PG[("PostgreSQL 18<br/>row-level security per organization,<br/>messages and records hash-partitioned,<br/>every row sealed with a MAC")]
  Redis[("Redis<br/>sessions, rate limits,<br/>realtime event bus")]
  Blob[("File storage<br/>encrypted file bytes")]
  SFU["LiveKit SFU<br/>media for calls"]
  Mail["Mail (SMTP)"]

  Sync -- "HTTPS (REST)" --> API
  Sync -- "WebSocket (30 s single-use ticket)" --> API
  Sync -- "call signaling" --> Calls
  UI -- "media" --> SFU
  API --> PG
  API --> Redis
  API --> Blob
  API --> Mail
  Calls --> SFU
  Calls -- "call history" --> Worker
  Worker --> PG
  Worker --> Blob
  Worker --> Redis
  Tools --> PG
```

### What runs where

| Part | Job |
|---|---|
| `frontend/` | The app. Signs in, holds the device's encryption keys, decrypts everything locally, and loads each page's data only when that page is first opened. |
| `backend/cmd/api` | The only service that touches the database for users: REST and WebSocket, every module (auth, chat, comms, files, tickets, projects, roles, org, security, settings, approvals). Scales by running more copies behind a load balancer. |
| `backend/cmd/calls` | Call signaling and room control. Rooms are pinned to one instance by hashing the room id. |
| `backend/cmd/worker` | Background jobs, safe to run on several nodes: ticket timing, erasing deleted files, erasing moments after 24 hours, integrity scan, deleting organizations after their 30-day wait. |
| PostgreSQL | The system of record. Tenant isolation by row-level security; tamper detection by a MAC on every row and an append-only ledger. |
| Redis | Sessions, rate limits and the realtime event bus between API nodes. |

More detail: [backend/docs/ARCHITECTURE.md](backend/docs/ARCHITECTURE.md), [backend/docs/ENCRYPTED_PAYLOADS.md](backend/docs/ENCRYPTED_PAYLOADS.md),
[backend/docs/API.md](backend/docs/API.md).
