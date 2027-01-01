#!/usr/bin/env bash
# Run all the end-to-end tests of l8bus on a KIND cluster:
#   ./test.sh
# It takes no arguments. Every run creates a new cluster, deploys the vnets and
# vnics built from this l8bus checkout, runs every suite and removes the cluster:
# an existing cluster is never used. kindctl and l8services are taken from the
# directories next to l8bus, and cloned when they are not there.
# It shows a live status of the step or test that is running, and ends with a report
# of every test. All the other output goes to files: the report, the logs of the
# setup and of every suite, and the pod logs of a failed suite are saved under
# ~/.cache/l8bus-e2e/reports.
set -euo pipefail

CLUSTER="l8e2e"
SUITES="functional recovery scale"
CACHE="${HOME}/.cache/l8bus-e2e"

for tool in docker kind kubectl go git curl tar sha256sum setsid; do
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
    echo "getting $1 from GitHub..." >&2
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

REPORT="${CACHE}/reports/$(date +%Y%m%d-%H%M%S)"
mkdir -p "${REPORT}"

job="" # the process group of the command that is running
ticks=0
[ -t 1 ] && TTY=1 || TTY=""

# start <log> <command...>: runs the command in the background, in its own
# process group, so that an interrupted run can stop all of it
start() {
  local log="$1"
  shift
  setsid "$@" >"${log}" 2>&1 </dev/null &
  job=$!
}

# status <text>: the live line, updated in place with a spinner. Without a
# terminal it is printed every 15 seconds.
status() {
  local spin='|/-\' width
  ticks=$((ticks + 1))
  if [ -n "${TTY}" ]; then
    width="$(tput cols 2>/dev/null || echo 80)"
    local line="  ${spin:$((ticks % 4)):1} $1"
    printf '\r\033[K%s' "${line:0:$((width - 1))}"
  elif [ $((ticks % 15)) -eq 0 ]; then
    echo "  ... $1"
  fi
}

# line <text>: a final line, in place of the live one
line() {
  [ -z "${TTY}" ] || printf '\r\033[K'
  echo "  $1"
}

clock() { printf '%02d:%02d' $(($1 / 60)) $(($1 % 60)); }

# The last thing a log says
last_of() {
  tail -n 5 "$1" 2>/dev/null | tr '\r' '\n' | sed 's/\x1b\[[0-9;]*[A-Za-z]//g' |
    tr -cd '[:print:]\n' | grep -v '^ *$' | tail -n 1 || true
}

# step <title> <log> <command...>
step() {
  local title="$1" log="$2" began="${SECONDS}"
  shift 2
  start "${log}" "$@"
  while kill -0 "${job}" 2>/dev/null; do
    status "${title} $(clock $((SECONDS - began)))  $(last_of "${log}")"
    sleep 1
  done
  if wait "${job}"; then
    line "${title} ... done ($(clock $((SECONDS - began))))"
  else
    line "${title} ... FAILED ($(clock $((SECONDS - began)))), see ${log}"
    return 1
  fi
}

# summary <report>: the counts, and every test that failed or did not run, with
# the reason. It is the last thing a run shows.
summary() {
  awk '
    function add(text) { bad[++bads] = text }
    /^=== / { suite = $2; test = ""; block = ""; next }
    /^FAILED:|^All the suites/ { exit }
    /^  PASS / { passed++; test = ""; block = ""; next }
    /^  SKIP / { skipped++; test = ""; block = ""; next }
    /^  FAIL / { failed++; add("FAIL     " suite " / " $2); test = bads; block = ""; next }
    /^  NOT RUN / { notrun++; add("NOT RUN  " suite " / " $3); test = ""; block = ""; next }
    /^  DEPLOY FAILED/ { add("FAIL     " suite ": the deploy failed"); block = bads; next }
    /^  No test ran:/ { add("FAIL     " suite ": no test ran"); block = bads; next }
    /^  The test process crashed:/ { add("FAIL     " suite ": the test process crashed"); block = bads; test = ""; next }
    /^      / && NF {
      line = $0; sub(/^ +/, "", line)
      if (block != "") reason[block] = line
      else if (test != "") reason[test] = line
    }
    END {
      printf "\n==================== RESULT ====================\n"
      printf "%d passed, %d failed, %d not run, %d skipped\n", passed, failed, notrun, skipped
      for (i = 1; i <= bads; i++) {
        print "  " bad[i]
        if (i in reason) print "             " reason[i]
      }
    }' "$1"
}

# Stops what is still running and removes the cluster
cleanup() {
  if [ -n "${job}" ] && kill -0 "${job}" 2>/dev/null; then
    echo ""
    echo "Interrupted, stopping..."
    kill -TERM -- "-${job}" 2>/dev/null || true
    wait "${job}" 2>/dev/null || true
  fi
  step "removing the cluster ${CLUSTER}" "${REPORT}/cluster-remove.log" "${KINDCTL}/kindctl" stop "${CLUSTER}" || true
  if [ -f "${REPORT}/report.txt" ]; then
    summary "${REPORT}/report.txt"
    if [ -z "${failed}" ]; then
      echo "ALL PASSED"
    else
      echo "FAILED. Details: ${REPORT}/report.txt"
    fi
  fi
}

echo "=== cluster"
# A cluster left by an interrupted run is removed, never used
step "removing any previous ${CLUSTER} cluster" "${REPORT}/cluster-remove.log" \
  "${KINDCTL}/kindctl" stop "${CLUSTER}" || exit 1
# Removed however the run ends
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if ! step "creating the cluster ${CLUSTER}" "${REPORT}/cluster.log" \
  "${KINDCTL}/kindctl" start "${CLUSTER}" 1 3; then
  tail -n 5 "${REPORT}/cluster.log" | sed 's/^/      /'
  exit 1
fi

# The names of the tests of a suite, whether they ran or not
tests_of() {
  local file
  for file in *_test.go; do
    if grep -q "^//go:build e2e && $1\$" "${file}"; then
      sed -n 's/^func \(Test[A-Za-z0-9_]*\)(t \*testing.T).*/\1/p' "${file}"
    fi
  done
}

# run_tests <suite>: runs the tests of the suite, showing each result as it comes
# and, until then, the test that is running and for how long
run_tests() {
  local log="${REPORT}/$1.log" total began="${SECONDS}" since="${SECONDS}"
  local shown=0 current="" now running number alive=1
  total="$(tests_of "$1" | wc -l)"
  start "${log}" env E2E_CLUSTER="${CLUSTER}" GO111MODULE=off \
    go test -tags="e2e,$1" -count=1 -v -timeout=30m .
  while [ -n "${alive}" ]; do
    kill -0 "${job}" 2>/dev/null || alive=""
    # The results that came since the last look
    while read -r _ result name took; do
      line "$(printf '%-8s %s %s' "${result%:}" "${name}" "${took}")"
      shown=$((shown + 1))
    done < <(grep -E '^ *--- (PASS|FAIL|SKIP): ' "${log}" | tail -n +$((shown + 1)))
    read -r number running < <(awk '
      /^=== RUN / { name = $3; n++ }
      /^ *--- (PASS|FAIL|SKIP): / { if ($3 == name) name = "" }
      END { print n + 0, name }' "${log}") || true
    if [ "${running}" != "${current}" ]; then
      current="${running}"
      since="${SECONDS}"
    fi
    if [ -n "${alive}" ]; then
      now="${SECONDS}"
      if [ -n "${current}" ]; then
        status "running  ${current} (${number} of ${total}) $(clock $((now - since)))"
      else
        status "compiling and waiting for the vnets and vnics $(clock $((now - began)))"
      fi
      sleep 1
    fi
  done
  [ -z "${current}" ] || line "$(printf '%-8s %s (did not finish)' FAIL "${current}")"
  [ -z "${TTY}" ] || printf '\r\033[K'
  wait "${job}"
}

# report_suite <suite>: prints the result of each test of the suite, with the
# output of the ones that failed
report_suite() {
  local log="${REPORT}/$1.log"
  echo ""
  echo "=== $1"
  if [ ! -f "${log}" ]; then
    echo "  DEPLOY FAILED, no test ran. The end of ${REPORT}/$1-deploy.log:"
    tail -n 5 "${REPORT}/$1-deploy.log" | sed 's/^/      /'
    return 0
  fi
  awk -v expected="$(tests_of "$1" | tr '\n' ' ')" '
    /^=== (RUN|CONT|PAUSE|NAME) / { current = $3; if ($2 == "RUN") started[current] = 1; next }
    /^ *--- (PASS|FAIL|SKIP): / {
      name = $3; result[name] = substr($2, 1, length($2) - 1); took[name] = $4; current = ""; next
    }
    /^(panic:|fatal error:)/ { crashed = 1 }
    crashed { if (NF && crashLines++ < 5) crash = crash "      " $0 "\n"; next }
    current != "" { lines[current, ++n[current]] = $0; next }
    !/^(PASS|FAIL|ok|exit status)/ { other = other "      " $0 "\n" }
    END {
      count = split(expected, names, " ")
      for (i = 1; i <= count; i++) {
        name = names[i]
        if (name in result) printf "  %-8s %s %s\n", result[name], name, took[name]
        else if (name in started) printf "  %-8s %s (did not finish)\n", "FAIL", name
        else printf "  %-8s %s\n", "NOT RUN", name
        if (result[name] == "FAIL" || (name in started && !(name in result)))
          for (j = (n[name] > 5 ? n[name] - 4 : 1); j <= n[name]; j++) print "      " lines[name, j]
        if (name in started) ran++
      }
      if (crash != "") printf "  The test process crashed:\n%s", crash
      if (ran == 0 && other != "") printf "  No test ran:\n%s", other
    }' "${log}"
}

# The logs of the pods, before the next deployment removes them
save_pod_logs() {
  local dir="${REPORT}/$1-pods" pod
  mkdir -p "${dir}"
  echo "  saving the pod logs..."
  kubectl --context "kind-${CLUSTER}" -n l8test get pods -o wide >"${dir}/pods.txt" 2>&1 || true
  for pod in $(kubectl --context "kind-${CLUSTER}" -n l8test get pods -o name); do
    kubectl --context "kind-${CLUSTER}" -n l8test logs "${pod}" >"${dir}/${pod#pod/}.log" 2>&1 || true
  done
}

failed=""
for suite in ${SUITES}; do
  echo "=== ${suite}"
  # Each suite starts from fresh processes: tests leave services and counters behind
  if ! step "deploying" "${REPORT}/${suite}-deploy.log" \
    env L8BUS="${L8BUS}" L8SERVICES="${L8SERVICES}" "${KINDCTL}/go/deploy.sh" "${CLUSTER}"; then
    failed="${failed} ${suite}"
    save_pod_logs "${suite}"
    continue
  fi
  # The tests use the standard library only, so they need no module. Listing the
  # files instead would ignore the build tags.
  if ! run_tests "${suite}"; then
    failed="${failed} ${suite}"
    save_pod_logs "${suite}"
  fi
done

{
  echo "==================== REPORT ===================="
  for suite in ${SUITES}; do
    report_suite "${suite}"
  done
  echo ""
  if [ -z "${failed}" ]; then
    echo "All the suites passed."
  else
    echo "FAILED:${failed}"
  fi
  echo "This report, the full output and the pod logs: ${REPORT}"
} | tee "${REPORT}/report.txt"
[ -z "${failed}" ]
