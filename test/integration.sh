#!/usr/bin/env bash

# Integration test: runs the kubectl-cost usage examples against the cluster of
# the current kube context, which must have Kubecost installed in the
# "kubecost" namespace with the release name "kubecost".
#
# Usage: test/integration.sh BINARY [ARGS...]
#
# ARGS are passed to every command, for example:
#   test/integration.sh ./cmd/kubectl-cost/kubectl-cost --context my-cluster
#   test/integration.sh ./cmd/kubectl-cost/kubectl-cost --use-v2
#
# Pass --use-v2 (or set KUBECTL_COST_USE_V2=true) for Kubecost v2 and earlier.
#
# Commands that need older data are reported as skipped, not failed, if the
# install is too new to have it or its license limits the window.

set -o errexit
set -o nounset
set -o pipefail

if [[ $# -lt 1 ]]; then
  echo "usage: $0 BINARY [ARGS...]" >&2
  exit 2
fi

binary=$1
shift

args=("$@")
# The same arguments without --use-v2, to test selecting v2 with the env var.
args_without_v2=()
use_v2=${KUBECTL_COST_USE_V2:-false}
for arg in "$@"; do
  case $arg in
    --use-v2 | --use-v2=true) use_v2=true ;;
    --use-v2=false)
      use_v2=false
      args_without_v2+=("$arg")
      ;;
    *) args_without_v2+=("$arg") ;;
  esac
done

if [[ $use_v2 == true ]]; then
  service=kubecost-cost-analyzer
else
  service=kubecost-frontend
fi

# https://stackoverflow.com/questions/59895/how-do-i-get-the-directory-where-a-bash-script-is-located-from-within-the-script
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" &>/dev/null && pwd)

logs=$(mktemp -d)
trap 'rm -rf "$logs"' EXIT

pids=()
names=()
expected=()

# start EXPECT COMMAND... runs a command in the background. EXPECT is "pass",
# "fail", or "pass-or-skip" for commands that need older data.
start() {
  local expect=$1
  shift
  local i=${#pids[@]}
  "$@" >"$logs/$i" 2>&1 </dev/null &
  pids+=("$!")
  names+=("$*")
  expected+=("$expect")
}

# run ARGS... runs the binary with ARGS and the extra arguments.
run() {
  start pass "$binary" "$@" ${args[@]+"${args[@]}"}
}

# run_old_data ARGS... is run, for commands that need older data.
run_old_data() {
  start pass-or-skip "$binary" "$@" ${args[@]+"${args[@]}"}
}

# Show the projected monthly rate for each namespace
# based on the last 5 days of activity.
run namespace --window 5d

run predict --window-cost 1d -f "${script_dir}/multi.yaml"
run predict --window-cost 1d --no-usage -f "${script_dir}/multi.yaml"
run predict --window-cost 1d --hide-diff --show-total -f "${script_dir}/multi.yaml"

# Show how much each namespace cost over the past 5 days
# with additional CPU and memory cost and without efficiency.
run namespace \
  --historical \
  --window 5d \
  --show-cpu \
  --show-memory \
  --show-efficiency=false

# Show the projected monthly rate for each controller
# based on the last 5 days of activity with PV (persistent
# volume) cost breakdown.
run controller --window 5d --show-pv

# Show costs over the past 5 days broken down by the value
# of the "app" label:
run label --historical -l app

# Show the projected monthly rate for each deployment
# based on the last month of activity with CPU, memory,
# GPU, PV, network, shared, and load balancer cost breakdown.
run_old_data deployment --window month -A

# Show the projected monthly rate for each deployment
# in the "kubecost" namespace based on the last 3 days
# of activity with CPU cost breakdown.
run deployment \
  --window 3d \
  --show-cpu \
  -n kubecost

# The same, but naming the Kubecost namespace and service explicitly.
run deployment \
  --window 3d \
  --show-cpu \
  -n kubecost \
  -N kubecost \
  --service-name "$service"

# Show how much each pod in the "kube-system" namespace
# cost yesterday, including CPU-specific cost.
run_old_data pod \
  --historical \
  --window yesterday \
  --show-cpu \
  -n kube-system

run node --historical --window 7d --show-cpu --show-memory

# Show request sizing recommendations and estimated savings
run savings
run savings --window 7d

# use proxy
run namespace --use-proxy

# The env var on its own must select v2. On a v3 install there is no v2 service,
# so asking for v2 has to fail.
if [[ $use_v2 == true ]]; then
  expect=pass
else
  expect=fail
fi
start "$expect" env KUBECTL_COST_USE_V2=true "$binary" namespace ${args_without_v2[@]+"${args_without_v2[@]}"}

failed=()
skipped=()
for i in "${!pids[@]}"; do
  status=0
  wait "${pids[$i]}" || status=$?

  echo "=== ${names[$i]} (exit $status, expected to ${expected[$i]})"
  cat "$logs/$i"

  if [[ ${expected[$i]} == pass-or-skip && $status -ne 0 ]]; then
    if grep -qE '^Error: (no cost data found|.*Enterprise feature: requested window)' "$logs/$i"; then
      skipped+=("${names[$i]}")
    else
      failed+=("${names[$i]} (exit $status, expected to ${expected[$i]})")
    fi
  elif [[ ${expected[$i]} == pass && $status -ne 0 ]] || [[ ${expected[$i]} == fail && $status -eq 0 ]]; then
    failed+=("${names[$i]} (exit $status, expected to ${expected[$i]})")
  fi
done

if [[ ${#skipped[@]} -gt 0 ]]; then
  echo
  echo "SKIPPED ${#skipped[@]} of ${#pids[@]} commands (no data that old, or limited by license):"
  printf '  %s\n' "${skipped[@]}"
fi

if [[ ${#failed[@]} -gt 0 ]]; then
  echo
  echo "FAILED ${#failed[@]} of ${#pids[@]} commands:"
  printf '  %s\n' "${failed[@]}"
  exit 1
fi

echo
echo "$((${#pids[@]} - ${#skipped[@]})) of ${#pids[@]} commands behaved as expected."
