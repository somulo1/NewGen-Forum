#!/bin/bash
# First start of the Docker Postgres: Hub's four roles and database, then the call centre's two roles and database.
set -euo pipefail
export PSQL="psql -v ON_ERROR_STOP=1 --username $POSTGRES_USER"
bash /scripts/hub-db.sh
bash /scripts/callcenter-db.sh
