#!/usr/bin/env bash
# Moves the data of the ./dev.sh setup (Postgres on :5433 in $HUB_PGDATA, files in backend/data/blobs) into the Docker stack,
# together with the keys that data is sealed with. Replaces what the Docker stack holds. Run through: docker/up.sh import
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
ENVF="$ROOT/.env.docker"
HUB_ENV="$ROOT/backend/.env"
CC_ENV="$ROOT/call-management/callcenter/.env.dev"
HUB_PGDATA=${HUB_PGDATA:-$HOME/.local/share/hub-pg}
PG_CTL=${PG_CTL:-$(ls /usr/lib/postgresql/*/bin/pg_ctl 2>/dev/null | sort -V | tail -1)}
compose() { docker compose -f "$ROOT/compose.yaml" --env-file "$ENVF" "$@"; }
LOCAL="psql -h /tmp -p 5433 -U hubadmin -d postgres -XAtq"

[[ -f "$ENVF" ]] || { echo "run docker/up.sh first" >&2; exit 1; }
[[ -f "$HUB_ENV" ]] || { echo "no $HUB_ENV: nothing to import" >&2; exit 1; }

value() { grep -E "^$2=" "$1" 2>/dev/null | tail -1 | cut -d= -f2- | sed -E "s/^['\"]//; s/['\"]$//"; }
take() {   # copy KEY from a local env file into .env.docker
  local v; v=$(value "$1" "$2"); [[ -n "$v" ]] || return 0
  local tmp; tmp=$(mktemp); grep -vE "^$2=" "$ENVF" > "$tmp"; printf '%s=%s\n' "$2" "$v" >> "$tmp"
  cat "$tmp" > "$ENVF"; rm -f "$tmp"
}
for k in HUB_KEK HUB_MAC_KEY HUB_BLIND_KEY HUB_TOKEN_KEY HUB_LEDGER_KEY HUB_CALLS_SECRET HUB_DB_GUARD; do take "$HUB_ENV" "$k"; done
for k in HUB_PBX_SIGNING_KEY CC_HUB_PUBLIC_KEY CC_KEK CC_SIP_SECRET RING_TOKEN; do take "$CC_ENV" "$k"; done
echo "keys of the local setup copied into $ENVF"

STARTED=0
if ! pg_isready -q -h /tmp -p 5433; then
  [[ -d "$HUB_PGDATA" && -n "$PG_CTL" ]] || { echo "no local database at $HUB_PGDATA (set HUB_PGDATA)" >&2; exit 1; }
  "$PG_CTL" -D "$HUB_PGDATA" -o "-p 5433 -k /tmp" -l "$HUB_PGDATA/dev.log" -w start >/dev/null && STARTED=1
fi
trap '[[ $STARTED == 1 ]] && "$PG_CTL" -D "$HUB_PGDATA" -m fast stop >/dev/null 2>&1 || true' EXIT

compose up -d --wait postgres
compose stop api calls callcenter web >/dev/null
DB() { compose exec -T postgres sh -c 'psql -h 127.0.0.1 -p "$PGPORT" -U hubadmin -d postgres -XAtq -v ON_ERROR_STOP=1'; }

for pair in hub:hub_owner callcenter:callcenter_owner; do
  db=${pair%%:*}; owner=${pair##*:}
  [[ $($LOCAL -c "select 1 from pg_database where datname='$db'") == 1 ]] || { echo "skip $db: not in the local database"; continue; }
  echo "copying database $db"
  printf 'drop database if exists %s with (force);\ncreate database %s owner %s;\n' "$db" "$db" "$owner" | DB
  pg_dump -h /tmp -p 5433 -U hubadmin -Fc "$db" |
    compose exec -T postgres sh -c "pg_restore -h 127.0.0.1 -p \"\$PGPORT\" -U hubadmin -d $db --no-comments 2>&1 | grep -v 'already exists' || true"
done

if [[ -d "$ROOT/backend/data/blobs" ]]; then
  echo "copying files"
  docker run --rm -v hub_blobs:/dst -v "$ROOT/backend/data/blobs:/src:ro" alpine:3 \
    sh -c 'mkdir -p /dst/blobs && cp -a /src/. /dst/blobs/ && chown -R 65532:65532 /dst'
fi

compose up -d --wait
echo "done: sign in at http://localhost:3000 with your usual account"
