# callcenter — call management service

The API behind Hub's **Calls management** widget and the brain of every call. It holds no audio: Kamailio (SIP edge),
rtpengine (media relay) and Asterisk (media nodes, driven over ARI) carry the calls; callcenter decides who rings, who may
dial what, keeps the history and audit trail, and streams live events. Design: [../docs](../docs).

```
browser/app ──WSS──► Kamailio ──► Asterisk ◄──ARI── callcenter ◄──HTTPS── Hub
                      │  ▲            │                │
                      ▼  │            ▼                ├── Postgres (calls, routing, audit)
                   rtpengine       carriers            └── Redis (limits, presence, live events)
```

## Layout

| Path | What |
|---|---|
| `cmd/callcenter` | the binary: migrates, then serves the public API and the private listener |
| `internal/engine` | call control over ARI: inbound ring groups, outbound with trunk failover, hang-ups |
| `internal/outbound` | approves an outbound call (number rules, caller ID, limits) before the device dials |
| `internal/routing` | public numbers, opening hours and where calls go |
| `internal/directory` | organisation settings, extensions, devices and SIP credentials |
| `internal/edge` | the device check Kamailio asks for, and its cache purge |
| `internal/ops` | operator API: trunks, numbers, organisation limits |
| `migrations` | schema `cc` with row-level security per organisation |
| `deploy` | Docker Compose for the service host; Kamailio and Asterisk configs |

## Listeners

* **Public** (`CC_HTTP_ADDR`, behind a TLS proxy): `/v1/me`, `/v1/calls`, `/v1/admin`, `/v1/routing`, `/v1/live`, `/healthz`, `/readyz`.
  Every request carries a Hub pass (`POST /pbx/token` on Hub, Ed25519, 5 minutes).
* **Private** (`CC_INTERNAL_ADDR`, private network only, `X-Internal-Token`): `/internal/sip/device` for Kamailio,
  `/internal/ops` for operators, `/metrics`.

## Keys

```sh
openssl genpkey -algorithm ed25519 -out hub-pbx.pem
openssl pkey -in hub-pbx.pem -outform DER | tail -c 32 | base64          # Hub: HUB_PBX_SIGNING_KEY
openssl pkey -in hub-pbx.pem -pubout -outform DER | tail -c 32 | base64  # callcenter: CC_HUB_PUBLIC_KEY
openssl rand -base64 48                                                   # CC_INTERNAL_TOKEN, CC_SIP_SECRET, CC_TURN_SECRET
```

Hub also needs `HUB_PBX_URL` (the public URL of this service). Delete `hub-pbx.pem` once both values are stored.

## Run

Service host (callcenter, Postgres 18, Redis, coturn):

```sh
cd deploy && cp .env.example .env    # fill every value
docker compose up -d postgres
docker compose exec -T postgres psql -U ccowner cc < roles.sql   # set the callcenter_app password first
docker compose up -d
```

Media hosts (Kamailio 6, rtpengine, Asterisk 22 LTS) install from their vendor packages and use the files in
`deploy/kamailio` and `deploy/asterisk`. Asterisk does not read environment variables, so render its files once:
`envsubst < pjsip.conf > /etc/asterisk/pjsip.conf` (likewise `ari.conf`, `http.conf`). Kamailio reads its values from the
environment (`#!defenvs`); set them in its systemd `EnvironmentFile`. Put the Asterisk addresses in `dispatcher.list` and
`address.list`; only those addresses may ring devices.

Then, through the operator API, register trunks and numbers:

```sh
curl -X PUT -H "X-Internal-Token: $TOKEN" http://10.0.0.10:8091/internal/ops/trunks/carrier-main -d '{"endpoint":"carrier-main","priority":10,"active":true}'
curl -X PUT -H "X-Internal-Token: $TOKEN" http://10.0.0.10:8091/internal/ops/numbers/+254700000000 -d '{"org_id":"…","trunk":"carrier-main","label":"Main line"}'
```

## Test

```sh
go test ./...   # pure tests always run
CC_TEST_OWNER_URL=postgres://ccowner@127.0.0.1:5432/cc CC_TEST_APP_URL=postgres://callcenter_app@127.0.0.1:5432/cc go test ./...
```

The database tests run the whole API and the call engine (against a fake Asterisk) on a real Postgres with an in-memory Redis.
