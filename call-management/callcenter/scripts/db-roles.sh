#!/usr/bin/env bash
# Creates the call centre's roles and database in an existing Postgres (safe to repeat). Used by dev-env.sh and by the
# Docker Postgres on its first start. Needs PSQL (a superuser psql command), CC_OWNER_PW and CC_APP_PW.
set -euo pipefail
: "${PSQL:?}" "${CC_OWNER_PW:?}" "${CC_APP_PW:?}"
$PSQL -d postgres -v ON_ERROR_STOP=1 -q <<SQL >/dev/null
do \$\$ begin
  if not exists (select 1 from pg_roles where rolname = 'callcenter_owner') then
    create role callcenter_owner login password '$CC_OWNER_PW' nosuperuser nocreaterole nocreatedb;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'callcenter_app') then
    create role callcenter_app login password '$CC_APP_PW' nosuperuser nocreaterole nocreatedb nobypassrls;
  end if;
end \$\$;
SQL
$PSQL -d postgres -tc "select 1 from pg_database where datname = 'callcenter'" | grep -q 1 ||
  $PSQL -d postgres -qc "create database callcenter owner callcenter_owner" >/dev/null
$PSQL -d callcenter -qc "revoke all on schema public from public; grant connect on database callcenter to callcenter_app" >/dev/null
