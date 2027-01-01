#!/usr/bin/env bash
# Run the end-to-end tests of l8bus on a kindctl cluster with 3 workers:
#   kindctl start <cluster> 1 3
#   ./test.sh <cluster> <suite> [go test flags]
# The suites are "functional", "recovery" (failures and recovery from them) and
# "scale". The services come from the kindctl repository (KINDCTL, default: next
# to l8bus), and are built from this l8bus checkout.
set -euo pipefail

usage() { echo "Usage: $0 <cluster> functional|recovery|scale [go test flags]"; exit 1; }
[ $# -ge 2 ] || usage
CLUSTER="$1"
SUITE="$2"
shift 2
case "${SUITE}" in functional | recovery | scale) ;; *) usage ;; esac
cd "$(dirname "${BASH_SOURCE[0]}")"
KINDCTL="${KINDCTL:-../../../kindctl}"
[ -x "${KINDCTL}/go/deploy.sh" ] || { echo "No kindctl checkout at ${KINDCTL}; set KINDCTL."; exit 1; }

L8BUS="$(cd ../.. && pwd)" "${KINDCTL}/go/deploy.sh" "${CLUSTER}"

# The tests use the standard library only, so they need no module. Listing the
# files instead would ignore the build tags.
E2E_CLUSTER="${CLUSTER}" GO111MODULE=off go test -tags="e2e,${SUITE}" -count=1 -v -timeout=30m "$@" .
