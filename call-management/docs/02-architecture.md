# 2. Architecture

## 2.1 The pieces

```
 ┌───────────── Hub frontend (browser + phone app) ─────────────┐        ┌──── Company systems ────┐
 │ Calls management screens        Softphone (SIP over WSS)     │        │ CRM, loan system, ERP,  │
 └──────┬──────────────────────────────────────┬────────────────┘        │ helpdesk, records, ...  │
        │ HTTPS + WSS (API, live events)       │ SIP/WSS + SRTP          └──▲──────────────────┬───┘
        ▼                                      ▼                            │ connectors        │ public API
 ┌──────────── callcenter (Go) ─────────────┐   ┌──────── Call engine ────────────────┐ (lookup,   │ + webhooks
 │ API gateway (Hub token + permissions) │   │ Kamailio: SIP edge, registrations,  │  actions)  │
 │ Directory: extensions, devices, DIDs  │◄──┤   load balancing, push wake-up,     │            │
 │ Routing: hours, IVR, queues, groups   │   │   fraud and flood guard             │            │
 │ Call control (ARI) + live call state  │──►│ rtpengine: SRTP relay, NAT, codecs  │            │
 │ Contacts + connectors (12)            │◄──┼────────────────────────────────────────────────────┘
 │ Recordings, campaigns, reports, audit │   │ Asterisk pool: IVR, queues, mixing, │
 └───┬────────┬─────────┬────────────┬───┘   │   recording, voicemail, transfer    │
     │        │         │            │       └───────────────┬─────────────────────┘
 Postgres   Redis    NATS JetStream  S3 (encrypted           │ SIP trunks (TLS + SRTP where offered)
 (config,   (live    (events)        recordings) ─► ClickHouse (reports)    ▼
  calls)    state)                                       Carriers ─► everyone's phones

 Hub backend (existing): sign-in, people, roles and permissions, the "Calls management" widget switch.
```

## 2.2 Who does what

| Component | Responsibility | Never does |
|---|---|---|
| **Hub frontend** (web and app) | Screens; the softphone; shows live state pushed by `callcenter`. | Talk to company systems or the call engine's control API; hold carrier or connector secrets. |
| **Hub backend** (existing Go app) | Sign-in, sessions, people, roles and permissions, organisation settings, widget switches. Issues the short-lived token `callcenter` trusts. | Call logic. It only answers "who is this, which organisation, and what may they do". |
| **callcenter** (new, Go) | The brain of every call: directory, routing decisions, call control, live state, contact lookup through connectors, recordings, campaigns, reports, audit, public API and webhooks. Owns its own databases. | Carry audio. Store company records permanently (it caches briefly and keeps a snapshot per call). |
| **Kamailio** (SIP edge) | Every SIP message in and out: device registrations, authentication, spreading calls across Asterisk nodes, push wake-up of phones, rate limits and attack blocking. Stateless; scales sideways. | Join call legs, play audio, decide business routing (it asks `callcenter` or follows its tables). |
| **rtpengine** (audio relay) | Relays encrypted audio, solves NAT, converts WebRTC audio to what carriers expect, and transcodes when needed. | Signalling or decisions. |
| **Asterisk pool** | Joins call legs; plays menus and hold music; queues; conferences; recording; voicemail. Every decision comes from `callcenter` through ARI. Nodes are interchangeable. | Hold routing rules or business data of its own; be reachable from the internet. |
| **Company systems** | Source of truth for contacts and their records. Receive outcomes, notes and events back if the company wants them. | Get written to without the organisation's explicit connector setup. |
| **Carriers** | Deliver calls to and from real phone numbers. | — |

## 2.3 Why a separate microservice

- **Different load and failure profile.** Call events are continuous and bursty; Hub's API is request/response. A slow call component must never slow Hub's sign-in, and the reverse.
- **Different secrets.** Carrier credentials, connector credentials and recording keys live only in `callcenter`.
- **Different compliance scope.** Recordings and companies' customer data have stricter retention and audit rules than the rest of Hub.
- **Scales on its own.** `callcenter` replicas, Kamailio nodes, rtpengine nodes and Asterisk nodes are each added independently as volume grows (10).
- **Replaceable parts.** The call engine sits behind one Go adapter (`engine`), and each company system behind its own connector, so either can change without touching the rest.

`callcenter` is written in **Go** (the same version as the Hub backend), uses **PostgreSQL** for configuration and call records, **Redis** for live state, caches and rate limits, **NATS JetStream** for the event stream, **ClickHouse** for reports, and **S3-compatible storage** for recordings. Every dependency is pinned to its newest stable release at build time, and deprecated or unmaintained libraries are not used. See 10 §10.8 for the dependency policy.

## 2.4 Inside callcenter

One Go module, one package per area, each with its own tables, so it stays maintainable as it grows:

| Package | Owns |
|---|---|
| `directory` | Organisations' SIP domains, extensions, devices, DIDs, caller IDs, trunks |
| `routing` | Business hours, holidays, IVR menus, ring groups, queues, inbound routes, outbound rules |
| `engine` | The only code that talks to Asterisk (ARI) and Kamailio (its control interface and tables). Turns their events into ours. |
| `calls` | Live call state, call records, legs, notes, outcomes |
| `contacts` | Contact lookup, the caller card, unknown callers |
| `connectors` | Each company system: lookups, actions, write-backs (12) |
| `recordings` | Archiving, encryption, playback, retention |
| `campaigns` | Lists, dialling, call-backs, do-not-call |
| `reports` | Live wallboard figures, and history from ClickHouse |
| `publicapi` | API keys, the public REST API, outgoing webhooks (12) |
| `audit` | The tamper-evident log |
| `push` | Waking phones for incoming calls (VoIP push) |

## 2.5 How Hub and callcenter trust each other

1. The person signs in to Hub as usual.
2. When the Calls management page opens, the frontend asks Hub's backend for a **short-lived call-service token**: a signed JWT, 5 minutes, refreshed in the background. It carries the person ID, organisation ID and the person's calls permissions (e.g. `calls.use`, `calls.supervise`, `calls.recordings.play`, `calls.campaigns.manage`). It carries no personal details.
3. The frontend sends that token to `callcenter` on every request and when opening the live-event WebSocket.
4. `callcenter` verifies the signature with Hub's **public** key (Ed25519; Hub keeps the private key) and **re-checks the permission needed for each action**. A missing permission is a `403`, and it is logged.
5. Which extension belongs to which person is stored in `callcenter` and managed by the organisation's admins from Hub.

Company systems use a different way in: API keys with scopes, described in 12 §12.5.

## 2.6 Live data flow (events)

```
Asterisk: channel ringing on extension 1003, caller +254712345678
   → engine adapter receives the ARI event and turns it into ours:
     call.ringing {call_id, org, ext 1003, from +254712345678, queue "Customer care"}
   → event published on NATS (subject calls.<org>.<call_id>)
   → contacts: Redis cache, else the organisation's connectors in order (≤ 300 ms budget)
   → live state in Redis, call row in Postgres
   → pushed to the person's live channel and to supervisors' wallboard channel
   → Hub shows the ringing card: "Grace Wanjiku · Gold customer · 2 open tickets"
   → webhook call.ringing sent to company systems that subscribed (12)
```

Every engine event is stored raw for 30 days (for replay and debugging) and processed **idempotently**, keyed by the engine's call and channel IDs, so duplicates and out-of-order delivery are harmless.

## 2.7 Request flow (actions)

```
Agent clicks "Transfer to 1004 (attended)"
   → POST /v1/calls/{id}/transfer {to: "1004", mode: "attended"} with the call-service token
   → callcenter checks calls.use and that the call is this agent's
   → engine adapter commands Asterisk through ARI
   → Asterisk emits events (consult leg ringing, answered, transfer complete)
   → callcenter updates state, writes the audit entry "1001 transferred call X to 1004"
   → every open screen updates from the live channel
```

Rule: **a screen never trusts its own view as the truth.** It sends commands and redraws from the events `callcenter` pushes, so the agent, the supervisor and the wallboard always agree.

## 2.8 Where things are stored

| Data | Store | Kept |
|---|---|---|
| Live call state (ringing, talking, on hold, who, since when) | Redis | Until the call ends + 1 hour |
| Configuration (extensions, devices, routing, connectors) | Postgres | Until deleted |
| Calls (one row per call, legs, notes, outcomes) | Postgres, partitioned by month | Organisation's retention setting (09) |
| Call history for reports | ClickHouse (copied from the event stream) | Same as calls |
| Events | NATS JetStream (stream), raw copy in Postgres | 7 days in the stream, 30 days raw |
| Recordings, voicemails | S3-compatible storage, encrypted per file; metadata in Postgres | Organisation's retention setting |
| Contact snapshot at the time of the call | On the call row (name, reference, source) | With the call. Never the full record. |
| Contact lookup cache | Redis | Set per connector, default 10 minutes |
| Audit log | Postgres, append-only, hash-chained | 7 years by default |

## 2.9 Every table is per organisation

Every table carries `org_id`, protected by Postgres row-level security (the same pattern as Hub). Every NATS subject and Redis key starts with the organisation, and every SIP request is checked against the organisation's own SIP domain. One organisation can never see, route to, or bill against another.
