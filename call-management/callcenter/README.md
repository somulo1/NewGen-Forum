# callcenter — call management service

The API behind Hub's **Calls management** widget and the brain of every call. It holds no audio: Kamailio (SIP edge),
rtpengine (media relay) and Asterisk (media nodes, driven over ARI) carry the calls; callcenter decides who rings, who may
dial what, queues callers, keeps the history and audit trail, and streams live events. Design: [../docs](../docs).

```
browser/app ──WSS──► Kamailio edges ──TLS+SRTP──► Asterisk nodes ◄──ARI (mTLS)── callcenter ◄──HTTPS── Hub
                      │  ▲  (DMQ)                     │                          │
                      ▼  │                            ▼                          ├── Postgres (calls, routing, audit)
                   rtpengine pool (Redis)          carriers                      └── Redis (limits, queues, presence, live)
```

## Layout

| Path | What |
|---|---|
| `cmd/callcenter` | the service: migrates, then serves the public API and the private listener |
| `cmd/loadcreds` | test-device credentials for SIPp load tests (refuses production) |
| `internal/engine` | call control over ARI: ring groups, queues, transfers, hold, outbound with trunk failover |
| `internal/outbound` | approves an outbound call (number rules, caller ID, per-person and organisation brakes) |
| `internal/routing` | public numbers, opening hours, queues and where calls go |
| `internal/directory` | organisation settings, extensions, devices, SIP credentials, outbound rules |
| `internal/presence` | agents' chosen status, and who is ringing, talking or wrapping up |
| `internal/edge` | the device check Kamailio asks for, and its cache purge |
| `internal/ops` | operator API: platform trunks, numbers, organisation limits |
| `internal/carriers` | organisations' own SIP trunks and numbers (bring your own carrier), pushed to Asterisk memory |
| `internal/recordings` | call recordings, encrypted per organisation, retention and audited playback |
| `internal/ring` | asks Hub to push a ringing call to the person's phone (locked or asleep) |
| `internal/store/migrations` | schema `cc`, row-level security per organisation |
| `deploy` | Compose for the service host; Kamailio, Asterisk, rtpengine and keepalived configs; SIPp load tests |

## API (public, every request carries a Hub pass)

Hub issues the pass (`POST /pbx/token`, Ed25519, 5 minutes) to people whose role holds a Calls management permission.

| Path | Permission | What |
|---|---|---|
| `/v1/me`, `/v1/me/devices`, `/v1/me/status` | calls.use | own extension, devices and SIP sign-in, availability |
| `POST /v1/calls`, `GET /v1/calls` | calls.use | approve an outbound call; history (supervisors: `?scope=org`) |
| `POST /v1/calls/{id}/hangup\|hold\|resume\|transfer` | calls.use | act on own call (supervisors: any call) |
| `/v1/admin/org`, `/extensions`, `/devices`, `/outbound-rules` | calls.admin | organisation set-up, fraud brakes |
| `/v1/admin/trunks`, `/v1/admin/numbers`, `POST /v1/admin/numbers/{id}/verify` | calls.admin | own carrier trunks and numbers |
| `/v1/routing/numbers`, `/hours`, `/queues` | calls.routing.manage | routes, opening hours, queues |
| `GET /v1/recordings`, `GET /v1/recordings/{id}/audio` | calls.recordings | list and play (every play is audited) |
| `DELETE /v1/recordings/{id}` | calls.recordings + calls.admin | delete a recording |
| `/v1/live` | any | live events (WebSocket; first message authenticates) |

Queues ring their ready agents `ring_all`, `longest_idle` or `round_robin`; callers hear music, agents get wrap-up time,
an agent who lets a call ring out is skipped for 15 seconds, and after `max_wait_sec` the caller overflows to other
extensions or a message. Agents on any call (inbound, outbound, ringing) are never offered another.

**Own carrier.** A trunk's host and inbound addresses must be public (IPv4 no wider than /24, IPv6 /48) and no other
organisation's trunk may use them; its password is sealed with `CC_KEK` and never returned. A claimed number takes no
calls and is not offered as caller ID until verified: start a check, then call the number through that carrier within 10
minutes. A verified own number only arrives through, and only leaves by, the organisation's own trunks.

**Recording** (`record_calls`, `recording_days` on `/v1/admin/org`): each connected call is recorded on its Asterisk
node; the file is fetched, encrypted with the organisation's key (AES-256-GCM in 64 KiB chunks; the key is sealed with
`CC_KEK`) into `CC_RECORDINGS_DIR`, and deleted from the node. Expired recordings are purged hourly.

**Phones that sleep.** When an extension rings, callcenter asks Hub (`CC_HUB_RING_URL`, `CC_HUB_RING_TOKEN`) to send an
urgent push; Kamailio (`tsilo`) holds the call up to 30 seconds so the woken phone can register and take it.

## Private listener (mutual TLS)

`CC_INTERNAL_ADDR` serves `/internal/sip/device` (Kamailio), `/internal/ops` (operators) and `/metrics`. In production
it only accepts clients with a certificate from the private CA, plus `X-Internal-Token`. The same CA signs the Kamailio
and Asterisk certificates; callcenter checks theirs when it calls ARI and Kamailio's RPC.

## Keys and certificates

```sh
openssl genpkey -algorithm ed25519 -out hub-pbx.pem
openssl pkey -in hub-pbx.pem -outform DER | tail -c 32 | base64          # Hub: HUB_PBX_SIGNING_KEY
openssl pkey -in hub-pbx.pem -pubout -outform DER | tail -c 32 | base64  # callcenter: CC_HUB_PUBLIC_KEY
openssl rand -base64 48                                                   # CC_INTERNAL_TOKEN, CC_SIP_SECRET, CC_TURN_SECRET
openssl rand -base64 32                                                   # CC_KEK (back it up: recordings need it)
openssl rand -base64 48                                                   # CC_HUB_RING_TOKEN = Hub's HUB_PBX_RING_TOKEN

# private CA, then one certificate per machine (callcenter, each edge, each Asterisk node), with its private IP as SAN
openssl req -x509 -newkey ed25519 -nodes -days 1825 -subj "/CN=callcenter private CA" -keyout ca.key -out ca.crt
openssl req -newkey ed25519 -nodes -subj "/CN=edge1" -addext "subjectAltName=IP:10.0.0.20" -keyout edge.key -out edge.csr
openssl x509 -req -in edge.csr -CA ca.crt -CAkey ca.key -days 365 -copy_extensions copy -out edge.crt
```

Hub also needs `HUB_PBX_URL`. Keep `ca.key` offline; delete `hub-pbx.pem` once both values are stored.

## Run

**Development:** `./dev.sh` at the repository root starts Postgres, Redis, Hub, the meetings service, this service (on
`:8095`, private `:8096`) and the web app. `scripts/dev-env.sh` makes its database, roles and secrets once (`.env.dev`).
With Docker usable by your user, it also starts `deploy/dev` (Kamailio `-A DEV`, rtpengine, one Asterisk on loopback), so
two signed-in people (two browsers, or a normal and a private window) can call each other's extensions; `HUB_TELEPHONY=off`
skips it.

**Production**, service host (callcenter, Postgres 18, Redis, coturn):

```sh
cd deploy && cp .env.example .env    # fill every value
docker compose up -d postgres
docker compose exec -T postgres psql -U ccowner cc < roles.sql   # set the callcenter_app password first
docker compose up -d
```

Media hosts install Kamailio 6, rtpengine and Asterisk 22 LTS from their vendor packages and use `deploy/kamailio`,
`deploy/rtpengine`, `deploy/asterisk` (its `sorcery.conf` keeps organisations' trunks in memory; callcenter pushes them
again whenever it takes over a node). Asterisk does not read the environment: render its files with `envsubst`. Run
at least two edges (DMQ shares registrations; keepalived or DNS SRV in front), two rtpengines (state in Redis), two
Asterisk nodes (the edges spread calls; calls on a node that fails are lost, new ones go to the others) and two callcenter
replicas (each node's call control moves to another replica within 15 seconds if one stops).

Register trunks and numbers through the operator API:

```sh
OPS="curl --cert ops.crt --key ops.key --cacert ca.crt -H X-Internal-Token:$TOKEN"
$OPS -X PUT https://10.0.0.10:8091/internal/ops/trunks/carrier-main -d '{"endpoint":"carrier-main","priority":10,"active":true}'
$OPS -X PUT https://10.0.0.10:8091/internal/ops/numbers/+254700000000 -d '{"org_id":"…","trunk":"carrier-main","label":"Main line"}'
```

## Test

```sh
go test ./...   # pure tests always run
export CC_TEST_OWNER_URL=postgres://ccowner@127.0.0.1:5432/cc CC_TEST_APP_URL=postgres://callcenter_app@127.0.0.1:5432/cc
scripts/test.sh # vet, gofmt, every test with -race, and a coverage floor (COVER_MIN, default 80%)
```

The database tests run the whole API and the call engine (against a fake Asterisk) on a real Postgres with an in-memory
Redis. Load: `deploy/loadtest/run.sh` on a staging stack (SIPp agents answer, a SIPp carrier sends calls); watch
`callcenter_answer_seconds`, `callcenter_queue_wait_seconds`, `callcenter_active_calls` and the media hosts.
