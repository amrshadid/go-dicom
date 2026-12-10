#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Starts or stops dcm4chee-arc 5.36.0 (LDAP, PostgreSQL and the archive, the
# minimum set of its documented single-host setup) for the UPS-RS acceptance
# test, dicomweb.TestWorklistAgainstDcm4cheeArc:
#
#   scripts/tools/dcm4chee-arc.sh start   # prints the GODICOM_DCM4CHEE_UPSRS line
#   scripts/tools/dcm4chee-arc.sh stop
#
# The images are pinned by digest (multi-platform indexes): an image that
# changes under a tag would change what the test means. Only the archive's
# HTTP port is published, on 127.0.0.1 (DCM4CHEE_HTTP_PORT, default 8080), so
# it clashes with nothing else the interop job runs. "start" returns only
# once the WORKLIST AE's UPS-RS service answers a search and a Workitem can be
# created there: the archive deploys for a minute or two after its port opens,
# and a test run in that window times out.
#
# Needs: docker and curl.
set -euo pipefail

ldap_image=dcm4che/slapd-dcm4chee@sha256:b49d1fc43d97ec3a2de3103a90fd65c75259426e114c67ef0f5b396fb72ec089      # 2.6.15-36.0
db_image=dcm4che/postgres-dcm4chee@sha256:1c494a4ba38635daec68a3c00457c3b50d2e9a4f34d0864a8fdcca027d098caa     # 17.11-36
arc_image=dcm4che/dcm4chee-arc-psql@sha256:1021cf98440c72defdaf9dffde5a4e3a9a27ae58bab88fa7778b349daf494029    # 5.36.0

prefix=godicom-dcm4chee
port=${DCM4CHEE_HTTP_PORT:-8080}
base="http://127.0.0.1:${port}/dcm4chee-arc/aets/WORKLIST/rs"
db_env=(-e POSTGRES_DB=pacsdb -e POSTGRES_USER=pacs -e POSTGRES_PASSWORD=pacs)

stop() {
  docker rm -f "$prefix-arc" "$prefix-db" "$prefix-ldap" >/dev/null 2>&1 || true
  docker network rm "$prefix" >/dev/null 2>&1 || true
}

start() {
  stop
  docker network create "$prefix" >/dev/null
  docker run -d --name "$prefix-ldap" --network "$prefix" --network-alias ldap "$ldap_image" >/dev/null
  docker run -d --name "$prefix-db" --network "$prefix" --network-alias db "${db_env[@]}" "$db_image" >/dev/null
  docker run -d --name "$prefix-arc" --network "$prefix" -p "127.0.0.1:${port}:8080" \
    "${db_env[@]}" -e WILDFLY_WAIT_FOR="ldap:389 db:5432" \
    "$arc_image" >/dev/null

  # Up to ten minutes: a cold runner pulls about 700 MB first.
  local deadline=$((SECONDS + 600)) code
  until code=$(curl -s -o /dev/null -w '%{http_code}' "$base/workitems?limit=1") && [[ $code == 200 || $code == 204 ]]; do
    if [[ $(docker inspect -f '{{.State.Running}}' "$prefix-arc" 2>/dev/null) != true ]]; then
      echo "dcm4chee-arc stopped while starting" >&2
      docker logs --tail 80 "$prefix-arc" >&2 || true
      exit 1
    fi
    if ((SECONDS > deadline)); then
      echo "dcm4chee-arc's UPS-RS service at $base did not answer within ten minutes (last status $code)" >&2
      docker logs --tail 80 "$prefix-arc" >&2 || true
      exit 1
    fi
    sleep 5
  done
  echo "GODICOM_DCM4CHEE_UPSRS=$base"
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  *) echo "usage: $0 start|stop" >&2; exit 2 ;;
esac
