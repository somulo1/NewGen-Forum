# 8. Data model and API

## 8.1 Main tables (PostgreSQL, callcenter's own database)

Every table has `org_id` and is protected by row-level security (2 §2.9). Only the main columns are shown.

```
-- directory
orgs_sip          (org_id PK, sip_domain UNIQUE, channel_limit, spend_cap_day, settings jsonb)
extensions        (id, org_id, number, person_id, display_name, did_id, rules jsonb, active)      UNIQUE(org_id, number)
devices           (id, org_id, extension_id, kind app|web|desk, hub_device_id, push_token_enc, mac, last_seen, revoked_at)
dids              (id, e164 UNIQUE, org_id, trunk_id, route_id, label)
caller_ids        (org_id, e164, label, allowed_for jsonb)
trunks            (id, org_id NULL=shared, carrier, address, auth_enc, tls bool, priority, cost_profile)

-- routing
routes            (id, org_id, name, steps jsonb)          -- hours → menu → queue …, or ask a connector
hours             (id, org_id, weekly jsonb, holidays jsonb, tz)
menus             (id, org_id, prompts jsonb, options jsonb, collect jsonb)   -- collect: digits checked by a connector
queues            (id, org_id, name, number, strategy, ring_sec, wrap_sec, max_wait_sec, overflow, sla_target_sec, outcomes jsonb)
queue_members     (queue_id, extension_id, skills jsonb, penalty)
ring_groups       (id, org_id, name, strategy, members uuid[])
outbound_rules    (org_id, allowed jsonb, hours jsonb, frequency jsonb)

-- calls (partitioned by month)
calls             (id uuid PK, org_id, engine_call_id, direction in|out, from_e164, to_e164, did, trunk_id,
                   route_id, ivr_path, queue_id, extension_id, person_id,
                   contact_refs jsonb, contact_name_snapshot, match_source, verified, verified_by,
                   status, result, outcome, outcome_fields jsonb, started_at, answered_at, ended_at,
                   wait_ms, ring_ms, talk_ms, hold_ms, wrap_ms, hung_up_by,
                   campaign_id, callback_id, api_client_id, transferred_from, quality_mos_avg)
call_legs         (call_id, seq, party, joined_at, left_at, role agent|consult|conference|supervisor)
call_events       (id, call_id, type, at, payload jsonb)
engine_events_raw (id, received_at, node, payload jsonb)              -- 30 days
call_notes        (id, call_id, author_person_id, text, created_at)
recordings        (id, call_id, storage_key, sha256, bytes, duration_ms, key_id, retain_until, legal_hold)
voicemails        (id, box, from_e164, contact_refs jsonb, storage_key, duration_ms, transcript, handled_by, handled_at)
agent_status_log  (extension_id, status, reason, from_at, to_at)

-- outbound
callback_requests (id, org_id, from_e164, contact_refs jsonb, queue_id, requested_at, due_at, assigned_to, tries, status, source)
campaigns         (id, org_id, name, queue_id, caller_id, window jsonb, max_tries, gap_min, mode, stop_outcomes, status, created_by, api_client_id)
campaign_targets  (campaign_id, contact_ref, e164, fields jsonb, tries, next_try_at, last_result, final, locked_by, locked_until)
dnc_numbers       (org_id, e164, reason, added_by, added_at, source manual|connector|api)

-- contacts and integrations (12)
captured_callers  (org_id, e164, name, reason, notes, captured_by, captured_at, linked_ref)
connectors        (id, org_id, kind, name, base_url, auth_enc, mapping jsonb, order, cache_sec, timeout_ms, enabled)
connector_actions (id, connector_id, key, label, request jsonb, fields jsonb, permission, when jsonb)
profiles          (key, version, defaults jsonb)          -- ready-made setups per industry (12 §12.7)
api_clients       (id, org_id, name, key_hash, scopes text[], allowed_ips cidr[], acts_for jsonb, created_by, revoked_at)
webhooks          (id, org_id, url, secret_enc, events text[], active)
webhook_deliveries(id, webhook_id, event_id, attempt, status, next_at)   -- 7 days

audit_events      (id bigserial, org_id, at, actor, action, target, details jsonb, prev_hash, hash)
```

Secrets (`*_enc`) are encrypted with per-organisation keys held in a key management service (09 §9.5). Indexes that matter: `calls(org_id, started_at desc)`, `calls(org_id, from_e164)`, `calls(org_id, to_e164)`, `calls(person_id, started_at)`, `calls(engine_call_id)`, `campaign_targets(campaign_id, next_try_at) where not final`.

`calls`, `call_events`, `engine_events_raw`, `audit_events` and `webhook_deliveries` are partitioned by month and dropped by partition when retention ends. Reports run on **ClickHouse**, fed from the event stream, so heavy reports never slow live calls.

## 8.2 REST API used by Hub (`/v1`, JSON, call-service token)

| Method & path | Permission | Purpose |
|---|---|---|
| `GET /me` | calls.use | My extension, devices, queues, status, softphone config |
| `POST /me/devices` | calls.use | Register this device; returns its SIP credentials |
| `DELETE /me/devices/{id}` | calls.use | Sign a device out |
| `PUT /me/status` | calls.use | Available / Away / DND … (+ reason) |
| `PUT /me/queues/{queue}` | calls.use | Log in or out of a queue |
| `POST /calls` | calls.use | Ask to place an outbound call (runs the checks in 05) |
| `GET /calls?from&to&dir&agent&queue&q&cursor` | calls.use (own) / calls.supervise (team) | Call history |
| `GET /calls/{id}` | as above | One call with timeline, notes, recording link |
| `POST /calls/{id}/hold`, `/resume`, `/transfer {to, mode}`, `/park`, `/conference {to}`, `/hangup` | calls.use | Call control |
| `POST /calls/{id}/notes`, `PUT /calls/{id}/outcome` | calls.use | Wrap-up |
| `POST /calls/{id}/verify` | calls.use | Record identity verification |
| `GET /lookup?number=` | calls.use | Caller card for a number |
| `GET /contacts/search?q=` | calls.use | Search the connected systems |
| `POST /contacts/actions/{action}` | the action's permission | Run a connector action (12 §12.3) |
| `POST /captured` | calls.use | Save an unknown caller's details |
| `GET /recordings/{id}/stream` | calls.recordings.play | Stream audio (audited) |
| `POST /recordings/{id}/download {reason}` | calls.recordings.download | Download (audited) |
| `GET /voicemails`, `PUT /voicemails/{id}/handled` | calls.use | Voicemail |
| `GET /callbacks`, `POST /callbacks/{id}/accept` | calls.use | Call-backs |
| `GET/POST /campaigns`, `POST /campaigns/{id}/start|pause|next` | calls.campaigns.manage / .run | Campaigns |
| `GET/POST/DELETE /dnc` | calls.dnc.manage | Do-not-call list |
| `GET /monitor` | calls.supervise | Wallboard snapshot |
| `POST /monitor/{extension} {mode: listen|whisper|barge}` | calls.supervise | Supervision (audited) |
| `GET /reports/{name}?range=` | calls.reports | Reports, CSV with `Accept: text/csv` |
| `GET/PUT /routing/*` | calls.routing.manage | Hours, menus, queues, groups, routes |
| `GET/PUT /directory/*` | calls.admin | Extensions, devices, numbers, caller IDs |
| `GET/PUT /connectors/*`, `/api-clients/*`, `/webhooks/*` | calls.integrations.manage | Integrations (12) |
| `GET /audit?…` | calls.audit | Compliance log |

Errors use Hub's format (`{ "error": { "code", "message" } }`). Lists use cursor pagination (`cursor`, `size` ≤ 100). Every write accepts an `Idempotency-Key` header.

The **public API** for company systems is a separate surface with API keys and scopes. It is described in 12 §12.5.

## 8.3 Live events to Hub (WebSocket `/v1/live`)

The frontend opens one WebSocket with the token. `callcenter` subscribes it to the channels the person may see: their own (`agent:{person}`), and for supervisors `queue:{id}` and `wallboard`.

| Event | Payload (main fields) | Who receives it |
|---|---|---|
| `call.ringing` | call_id, from, queue, waited_s, caller card | The agent being rung |
| `call.updated` | call_id, state, on_hold, legs, timer start | The agent on the call, supervisors |
| `call.ended` | call_id, result, wrap_until | The agent, supervisors |
| `agent.status` | extension, status, since | Supervisors, wallboard |
| `queue.status` | queue, waiting, longest_s, sla | Supervisors, wallboard |
| `alert` | id, text, severity | Supervisors |
| `callback.new` | id, queue, number | Agents in the queue |
| `contact.updated` | call_id, card | The agent (a slow lookup finished, or an action changed the record) |

Messages carry a sequence number. On reconnect, the frontend sends the last one it saw and gets what it missed, or a full snapshot.

## 8.4 How this maps to the existing Hub screens

The frontend's simulation (`frontend/logic/pbx/store.js`) already has one function per action, marked `PBX:`. Each is replaced by a call to the endpoints above, and its state comes from the live events. The screens stay as they are, apart from the sample data:

| Frontend function | Becomes |
|---|---|
| `dial(number)` | `POST /v1/calls`, then the softphone places the call |
| `answer()`, `decline()`, `endCall()`, `sendDtmf()` | The softphone (SIP); state from `call.updated` |
| `toggleHold()`, `transfer()`, `addToConference()`, `park()` | `POST /v1/calls/{id}/…`; state from `call.updated` |
| `finishWrap()` | `PUT /v1/calls/{id}/outcome` + notes |
| `supervise()` | `POST /v1/monitor/{ext}` |
| `campaignDial()` | `POST /v1/campaigns/{id}/next` |
| `customerOf()`, `customerByNumber()` | `GET /v1/lookup`, `GET /v1/contacts/search` (the card fields come from the connector mapping, not fixed loan fields) |
| history, voicemail, recordings, reports | The GET endpoints, paginated |
| `saveRouting()` | `PUT /v1/routing/*` |
| `simulateIncoming()`, `PbxCustomerSim` | Removed (real calls) |
| The loan-specific sample customers, dispositions and queues | Replaced by the organisation's connector data and its profile's outcomes and queues |
