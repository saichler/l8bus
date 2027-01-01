#!/usr/bin/env bash
# Run all the end-to-end tests of l8bus on a KIND cluster:
#   ./test.sh
# It takes no arguments. It creates the cluster, deploys the vnets and vnics
# built from this l8bus checkout, and runs every suite. The cluster is kept for
# the next run. kindctl and l8services are taken from the directories next to
# l8bus, and cloned when they are not there.
set -euo pipefail

CLUSTER="l8e2e"
SUITES="functional recovery scale"
CACHE="${HOME}/.cache/l8bus-e2e"

for tool in docker kind kubectl go git curl tar sha256sum; do
  command -v "${tool}" >/dev/null || { echo "${tool} is not installed"; exit 1; }
done
docker info >/dev/null 2>&1 || { echo "Docker is not running, or your user cannot use it"; exit 1; }

cd "$(dirname "${BASH_SOURCE[0]}")"
L8BUS="$(cd ../.. && pwd)"

# checkout <repository>: prints its directory
checkout() {
  local dir="${L8BUS}/../$1"
  if [ ! -d "${dir}" ]; then
    dir="${CACHE}/$1"
    if [ -d "${dir}" ]; then
      git -C "${dir}" pull -q --ff-only >&2
    else
      git clone -q "https://github.com/saichler/$1" "${dir}" >&2
    fi
  fi
  (cd "${dir}" && pwd)
}
KINDCTL="$(checkout kindctl)"
L8SERVICES="$(checkout l8services)"

# The cluster is usable when it has its 3 workers and every node is ready
cluster_ready() {
  local workers
  kind export kubeconfig --name "${CLUSTER}" >/dev/null 2>&1 &&
    kubectl --context "kind-${CLUSTER}" wait --for=condition=Ready nodes --all --timeout=120s >/dev/null 2>&1 &&
    workers="$(kubectl --context "kind-${CLUSTER}" get nodes -l '!node-role.kubernetes.io/control-plane' -o name)" &&
    [ "$(wc -l <<<"${workers}")" -eq 3 ]
}
if ! cluster_ready; then
  # Also removes what an interrupted run left behind
  "${KINDCTL}/kindctl" stop "${CLUSTER}"
  "${KINDCTL}/kindctl" start "${CLUSTER}" 1 3
fi

failed=""
for suite in ${SUITES}; do
  echo "=== ${suite}"
  # Each suite starts from fresh processes: tests leave services and counters behind
  L8BUS="${L8BUS}" L8SERVICES="${L8SERVICES}" "${KINDCTL}/go/deploy.sh" "${CLUSTER}"
  # The tests use the standard library only, so they need no module. Listing the
  # files instead would ignore the build tags.
  E2E_CLUSTER="${CLUSTER}" GO111MODULE=off go test -tags="e2e,${suite}" -count=1 -v -timeout=30m . ||
    failed="${failed} ${suite}"
done

echo ""
echo "The cluster ${CLUSTER} is still up; remove it with: ${KINDCTL}/kindctl stop ${CLUSTER}"
[ -z "${failed}" ] || { echo "FAILED:${failed}"; exit 1; }
echo "All the suites passed."
