#!/usr/bin/env bash
# Start everything for local development: Postgres and Redis (if not already up), api (which migrates the database and runs
# the background jobs itself), calls, the call centre (call-management/callcenter) and the Nuxt frontend.
#   ./dev.sh          run all
# Ctrl+C stops everything this script started.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")" && pwd)
cd "$ROOT/backend"
mkdir -p bin "$HOME/.cache/gotmp"; export GOTMPDIR="$HOME/.cache/gotmp"   # /tmp is small on some machines
set -a; source .env; set +a
HUB_REDIS_ADDR=${HUB_REDIS_ADDR:-127.0.0.1:6390}   # the same default the server uses; .env only needs it to point elsewhere

PIDS=()  # (all children share this script's process group, so cleanup kills the group)
HUB_PGDATA=${HUB_PGDATA:-$HOME/.local/share/hub-pg}
PG_CTL=${PG_CTL:-$(ls /usr/lib/postgresql/*/bin/pg_ctl 2>/dev/null | sort -V | tail -1)}
PG_STARTED=0
if ! pg_isready -q -h /tmp -p 5433; then
  if [[ -d "$HUB_PGDATA" && -n "$PG_CTL" ]]; then
    echo "starting postgres on :5433"
    "$PG_CTL" -D "$HUB_PGDATA" -o "-p 5433 -k /tmp" -l "$HUB_PGDATA/dev.log" -w start >/dev/null && PG_STARTED=1
  else
    echo "Postgres not reachable on :5433 and no data directory at $HUB_PGDATA (set HUB_PGDATA)." >&2; exit 1
  fi
fi
stop_pg() { [[ $PG_STARTED == 1 ]] && "$PG_CTL" -D "$HUB_PGDATA" -m fast stop >/dev/null 2>&1 || true; }
TEL_UP=0
stop_tel() { [[ $TEL_UP == 1 ]] && docker compose -p hub-telephony -f "$ROOT/call-management/callcenter/deploy/dev/docker-compose.yml" down >/dev/null 2>&1 || true; }
cleanup() { trap - EXIT INT TERM; echo; echo "stopping..."; stop_tel; stop_pg; kill 0; }
trap cleanup EXIT INT TERM

HUB_HTTP_ADDR=${HUB_HTTP_ADDR:-:8080}
REDIS_OFF=0; [[ "${HUB_REDIS:-}" == off ]] && REDIS_OFF=1   # no Redis at all: the API keeps an in-memory one, and serves the calls signalling itself

if [[ $REDIS_OFF == 0 ]]; then
LOCAL_ADDR=${HUB_REDIS_ADDR#*://}; LOCAL_ADDR=${LOCAL_ADDR##*@}   # accept redis://user:pass@host:port too
REDIS_HOST=${LOCAL_ADDR%:*}; REDIS_PORT=${LOCAL_ADDR##*:}
if ! (exec 3<>"/dev/tcp/$REDIS_HOST/$REDIS_PORT") 2>/dev/null; then
  if [[ "$REDIS_HOST" == 127.0.0.1 || "$REDIS_HOST" == localhost ]] && command -v redis-server >/dev/null; then
    echo "starting redis on :$REDIS_PORT"
    redis-server --port "$REDIS_PORT" --save "" --appendonly no >/dev/null & PIDS+=($!)
    sleep 1
  else
    echo "Redis not reachable at $HUB_REDIS_ADDR and cannot be started locally. Install redis or fix HUB_REDIS_ADDR." >&2; exit 1
  fi
fi
fi


# The call centre: its own database and roles in the same Postgres, its own Redis database, and the key pair Hub signs its
# passes with (all made once by its dev-env script).
CC_DIR="$ROOT/call-management/callcenter"
set -a; eval "$("$CC_DIR/scripts/dev-env.sh")"; set +a
CC_REDIS_DB=${CC_REDIS_DB:-2}
if [[ $REDIS_OFF == 1 ]]; then
  CC_REDIS_PORT=6391
  if command -v redis-server >/dev/null; then redis-server --port $CC_REDIS_PORT --save "" --appendonly no >/dev/null & PIDS+=($!); sleep 1; fi
  export CC_REDIS_URL=${CC_REDIS_URL:-redis://127.0.0.1:$CC_REDIS_PORT/$CC_REDIS_DB}
else
  export CC_REDIS_URL=${CC_REDIS_URL:-redis://${HUB_REDIS_PASS:+:$HUB_REDIS_PASS@}$REDIS_HOST:$REDIS_PORT/$CC_REDIS_DB}
fi
export CC_ENV=dev CC_HTTP_ADDR=${CC_HTTP_ADDR:-127.0.0.1:8095} CC_INTERNAL_ADDR=${CC_INTERNAL_ADDR:-127.0.0.1:8096}
export CC_HUB_ORIGINS=${CC_HUB_ORIGINS:-http://localhost:3000}
export HUB_PBX_URL=${HUB_PBX_URL:-http://127.0.0.1:${CC_HTTP_ADDR##*:}}
export CC_HUB_RING_URL=${CC_HUB_RING_URL:-http://127.0.0.1:${HUB_HTTP_ADDR##*:}/v1/pbx/ring} CC_RECORDINGS_DIR=${CC_RECORDINGS_DIR:-$CC_DIR/.recordings}

# Local telephony (Kamailio, rtpengine, Asterisk in Docker) so browsers can really call each other's extensions.
# HUB_TELEPHONY=off skips it; without Docker access the call centre still runs, but calls cannot connect.
prefix() { sed -u "s/^/[$1] /"; }
TEL_COMPOSE="$CC_DIR/deploy/dev/docker-compose.yml"
if [[ "${HUB_TELEPHONY:-on}" != off ]]; then
  if docker info >/dev/null 2>&1; then
    export MEDIA_IP=${MEDIA_IP:-$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") print $(i + 1)}')}
    export MEDIA_IP=${MEDIA_IP:-127.0.0.1} CALLCENTER_URL="http://$CC_INTERNAL_ADDR"
    echo "starting telephony (Kamailio, rtpengine, Asterisk; media on $MEDIA_IP)"
    docker compose -p hub-telephony -f "$TEL_COMPOSE" up -d --build --quiet-pull && TEL_UP=1
    docker compose -p hub-telephony -f "$TEL_COMPOSE" logs -f --no-log-prefix 2>&1 | prefix tel & PIDS+=($!)
    export CC_ARI_NODES="ast1|http://127.0.0.1:8088|callcenter|$ARI_PASSWORD" CC_KAMAILIO_RPC=http://127.0.0.1:5066/RPC
    export CC_SIP_WSS_URL=ws://127.0.0.1:5066 CC_EDGE_ENDPOINT=kamailio CC_VOICE_URL=http://127.0.0.1:8097
  else
    echo "telephony skipped: Docker is not usable by $USER (fix: sudo usermod -aG docker $USER, then log in again)" >&2
  fi
fi

go build -o bin/hub-api . ; go build -o bin/hub-calls ./cmd/calls
(cd "$CC_DIR" && go build -o "$ROOT/backend/bin/callcenter" ./cmd/callcenter)
if [[ $REDIS_OFF == 1 ]]; then
  HUB_WITH_CALLS=on HUB_CALLS_URL="http://127.0.0.1:${HUB_HTTP_ADDR##*:}/calls-signal" bin/hub-api 2>&1 | prefix api & PIDS+=($!)
else
  bin/hub-api    2>&1 | prefix api    & PIDS+=($!)
  bin/hub-calls  2>&1 | prefix calls  & PIDS+=($!)
fi
bin/callcenter 2>&1 | prefix callcenter & PIDS+=($!)
(cd "$ROOT/frontend" && npm run dev 2>&1 | prefix web) & PIDS+=($!)

echo "api :8080  calls :8090  callcenter :${CC_HTTP_ADDR##*:} (private :${CC_INTERNAL_ADDR##*:})  web :3000$([[ $TEL_UP == 1 ]] && echo "  sip ws :5066")   (Ctrl+C to stop)"
wait
