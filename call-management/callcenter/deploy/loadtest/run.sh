#!/usr/bin/env bash
# Inbound load test on a staging stack (never production): register AGENTS test devices, answer as them, and have a
# carrier send RATE calls a second to DID, each talking TALK ms. Watch callcenter_* metrics and Asterisk/Kamailio load.
#   EDGE=sip.staging.example.com:5061 ASTERISK=10.0.0.30:5060 DOMAIN=loadtest.sip.staging.example.com DID=+254700000001 \
#   AGENTS=200 RATE=20 TOTAL=20000 TALK=30000 ./run.sh devices.csv
set -euo pipefail
CSV=${1:?devices.csv from cmd/loadcreds}
UAS_PORT=${UAS_PORT:-5070}
sipp -sf agents.xml -t l1 -p "$UAS_PORT" -bg -trace_stat -fd 5 -stf agents.csv
sipp "$EDGE" -sf register.xml -inf "$CSV" -t l1 -m "$AGENTS" -r 50 -key domain "$DOMAIN" -key uas_port "$UAS_PORT"
sipp "$ASTERISK" -sf carrier.xml -m "$TOTAL" -r "$RATE" -l $((RATE * TALK / 1000 * 2)) -key did "$DID" -key talk "$TALK" \
  -trace_stat -fd 5 -stf carrier.csv -trace_rtt
