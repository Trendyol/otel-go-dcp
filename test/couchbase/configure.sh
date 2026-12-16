#!/bin/bash

set -m
set -euo pipefail

CB_USERNAME="${CB_USERNAME:-user}"
CB_PASSWORD="${CB_PASSWORD:-password}"
CB_BUCKET="${CB_BUCKET:-dcp-test}"

rm -f /tmp/cb-ready

/entrypoint.sh couchbase-server &

check_db() {
  curl --silent --fail --max-time 5 http://127.0.0.1:8091/pools > /dev/null
}

i=1
log() {
  echo "[$i] [$(date +"%T")] $*"
  i=$((i + 1))
}

max_wait=120
attempt=0
until check_db; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge "$max_wait" ]; then
    >&2 log "Timed out waiting for Couchbase Server after ${max_wait}s"
    exit 1
  fi
  >&2 log "Waiting for Couchbase Server to be available ..."
  sleep 1
done

init_ok=0
for init_try in $(seq 1 15); do
  if couchbase-cli cluster-init -c 127.0.0.1 \
    --cluster-name Cluster \
    --cluster-username "$CB_USERNAME" \
    --cluster-password "$CB_PASSWORD" \
    --services data \
    --cluster-ramsize 1024; then
    init_ok=1
    break
  fi
  >&2 log "cluster-init attempt ${init_try} failed; retrying ..."
  sleep 2
done
if [ "$init_ok" -ne 1 ]; then
  >&2 log "cluster-init failed after retries"
  exit 1
fi

couchbase-cli bucket-create -c 127.0.0.1 \
  --username "$CB_USERNAME" --password "$CB_PASSWORD" \
  --bucket "$CB_BUCKET" --bucket-type couchbase --bucket-ramsize 512 \
  --bucket-replica 0 --enable-flush 1 --wait

tries=0
while true; do
  body="$(curl -sf --max-time 5 -u "${CB_USERNAME}:${CB_PASSWORD}" \
    "http://127.0.0.1:8091/pools/default/buckets/${CB_BUCKET}" || true)"
  if [[ "$body" == *'"status":"healthy"'* ]]; then
    break
  fi
  tries=$((tries + 1))
  if [ "$tries" -ge 60 ]; then
    >&2 log "Timed out waiting for bucket ${CB_BUCKET} to become healthy"
    exit 1
  fi
  sleep 1
done

touch /tmp/cb-ready
log "couchbase-dev ready"

fg 1
