#!/usr/bin/env bash
# Development only: makes the call centre's database and roles in the local Hub Postgres, and its secrets (kept in
# .env.dev, never committed). Prints the variables for dev.sh to export. Safe to run on every start.
set -euo pipefail
HERE=$(cd "$(dirname "$0")/.." && pwd)
ENVF="$HERE/.env.dev"
PSQL=${PSQL:-psql -h /tmp -p 5433 -U hubadmin}
rnd() { openssl rand -base64 48 | tr -d '\n/+=' | cut -c1-48; }

if [[ ! -f "$ENVF" ]]; then
  umask 077
  key=$(mktemp)
  openssl genpkey -algorithm ed25519 -out "$key" 2>/dev/null
  {
    echo "HUB_PBX_SIGNING_KEY=$(openssl pkey -in "$key" -outform DER | tail -c 32 | base64)"
    echo "CC_HUB_PUBLIC_KEY=$(openssl pkey -in "$key" -pubout -outform DER | tail -c 32 | base64)"
    echo "CC_INTERNAL_TOKEN=$(rnd)"
    echo "CC_SIP_SECRET=$(rnd)"
    echo "CC_OWNER_PW=$(rnd)"
    echo "CC_APP_PW=$(rnd)"
  } > "$ENVF"
  rm -f "$key"
fi
grep -q '^CC_KEK=' "$ENVF" || echo "CC_KEK=$(openssl rand -base64 32)" >> "$ENVF"
grep -q '^RING_TOKEN=' "$ENVF" || echo "RING_TOKEN=$(rnd)" >> "$ENVF"
grep -q '^ARI_PASSWORD=' "$ENVF" || echo "ARI_PASSWORD=$(rnd)" >> "$ENVF"
set -a; source "$ENVF"; set +a

PSQL="$PSQL" "$HERE/scripts/db-roles.sh"

cat <<OUT
HUB_PBX_SIGNING_KEY=$HUB_PBX_SIGNING_KEY
CC_HUB_PUBLIC_KEY=$CC_HUB_PUBLIC_KEY
CC_INTERNAL_TOKEN=$CC_INTERNAL_TOKEN
CC_SIP_SECRET=$CC_SIP_SECRET
CC_KEK=$CC_KEK
CC_HUB_RING_TOKEN=$RING_TOKEN
HUB_PBX_RING_TOKEN=$RING_TOKEN
ARI_PASSWORD=$ARI_PASSWORD
CC_MIGRATE_URL=postgres://callcenter_owner:$CC_OWNER_PW@127.0.0.1:5433/callcenter?sslmode=disable
CC_DATABASE_URL=postgres://callcenter_app:$CC_APP_PW@127.0.0.1:5433/callcenter?sslmode=disable
OUT
