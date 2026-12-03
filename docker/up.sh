#!/usr/bin/env bash
# Runs the whole project from Docker images: Postgres, Redis, Hub (api, calls), the call centre, the web app, and the local
# telephony (Kamailio, rtpengine, Asterisk). Linux, host networking, everything bound to 127.0.0.1 (open http://localhost:3000).
#   docker/up.sh            build and start (secrets are made once in .env.docker, never committed)
#   docker/up.sh down       stop (data stays in Docker volumes)
#   docker/up.sh logs       follow the logs
#   docker/up.sh ps         what is running
#   docker/up.sh import     bring in the accounts, data and files of the ./dev.sh setup (replaces the Docker data)
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
ENVF="$ROOT/.env.docker"
compose() { docker compose -f "$ROOT/compose.yaml" --env-file "$ENVF" "$@"; }

docker info >/dev/null 2>&1 || { echo "Docker is not usable by $USER (fix: sudo usermod -aG docker $USER, then log in again)" >&2; exit 1; }

if [[ ! -f "$ENVF" ]]; then
  umask 077
  rnd() { openssl rand -base64 64 | tr -dc 'A-Za-z0-9' | head -c "${1:-40}"; }
  key=$(mktemp); openssl genpkey -algorithm ed25519 -out "$key" 2>/dev/null
  {
    "$ROOT/backend/scripts/gen-keys.sh"
    echo
    echo "# ---- call centre, Postgres and Redis (docker/up.sh) ----"
    echo "HUB_PBX_SIGNING_KEY=$(openssl pkey -in "$key" -outform DER | tail -c 32 | base64)"
    echo "CC_HUB_PUBLIC_KEY=$(openssl pkey -in "$key" -pubout -outform DER | tail -c 32 | base64)"
    echo "CC_KEK=$(openssl rand -base64 32)"
    for v in CC_INTERNAL_TOKEN CC_SIP_SECRET CC_OWNER_PW CC_APP_PW ARI_PASSWORD RING_TOKEN POSTGRES_PASSWORD REDIS_PASSWORD; do echo "$v=$(rnd 48)"; done
    echo "PG_PORT=55432"
    echo "REDIS_PORT=56379"
  } > "$ENVF"
  rm -f "$key"
  echo "secrets written to $ENVF (keep a copy; never commit it)"
fi

export MEDIA_IP=${MEDIA_IP:-$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") print $(i + 1)}')}
export MEDIA_IP=${MEDIA_IP:-127.0.0.1}   # where browsers send call audio (this machine's LAN address)

case "${1:-up}" in
  down) compose down ;;
  logs) compose logs -f ;;
  ps) compose ps ;;
  import) "$ROOT/docker/import-local.sh" ;;
  up)
    compose up -d --build --wait
    compose ps
    echo "ready: http://localhost:3000  (api :8080, callcenter :8095, sip ws :5066; logs: docker/up.sh logs)" ;;
  *) echo "usage: $0 [up|down|logs|ps|import]" >&2; exit 2 ;;
esac
