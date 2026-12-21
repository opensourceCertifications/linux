#!/usr/bin/env bash
## selector_integration.sh: opt-in integration test of the chaos file selector on the lab VMs.
## Usage: bash scripts/selector_integration.sh [--run-break NAME [--no-restore]] [--help]
## Run on the host from the repo root, with both VMs up (vagrant status). Never touches the host.
## Default (read-only): checks Vagrant SSH and monitor->testenv root SSH, builds the
##   integration-tagged selector test on monitor, runs it on testenv (it only selects files and
##   asserts no protected path or inode can be picked), then re-checks both SSH paths.
## --run-break NAME  DESTRUCTIVE: also runs one break on testenv (e.g. cheap/command_corrupt) via
##   the monitor, requires the init + operation_complete heartbeat on the report channel, and
##   re-checks SSH. Afterwards testenv is restored from the "clean" libvirt snapshot.
## --no-restore      with --run-break: leave the broken testenv in place for inspection.
## Console login cannot be automated here; the script prints the manual step.
## Exit status: 0 all checks passed, 1 a check failed, 2 usage or precondition error.

# Functions below are invoked indirectly through check "$@" and the EXIT trap.
# shellcheck disable=SC2317,SC2329
set -euo pipefail

SNAPSHOT=clean
BREAK=""
RESTORE=1
FAILED=0
BREAK_RAN=0

usage() {
	sed -n 's/^## \{0,1\}//p' "$0" | head -12
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--run-break)
		[[ $# -ge 2 ]] || {
			usage >&2
			exit 2
		}
		BREAK="$2"
		shift 2
		;;
	--no-restore)
		RESTORE=0
		shift
		;;
	--help | -h)
		usage
		exit 0
		;;
	*)
		usage >&2
		exit 2
		;;
	esac
done

if [[ ! "$BREAK" =~ ^(cheap|expensive)/[A-Za-z0-9_]+$ && -n "$BREAK" ]]; then
	echo "invalid break name: $BREAK (want cheap/<dir> or expensive/<dir>)" >&2
	exit 2
fi

cd "$(git rev-parse --show-toplevel)"

# vagrant prints a harmless fog warning on libvirt; keep output readable.
vg() {
	timeout "${VG_TIMEOUT:-120}" vagrant "$@" 2> >(grep -v 'fog\]\[WARNING' >&2)
}

check() {
	local name="$1"
	shift
	if "$@"; then
		echo "PASS  $name"
	else
		echo "FAIL  $name"
		FAILED=1
	fi
}

vagrant_ssh_ok() { vg ssh testenv -c 'true' > /dev/null; }
monitor_ssh_ok() {
	vg ssh monitor -c 'ssh -o BatchMode=yes -o ConnectTimeout=10 testenv true' > /dev/null
}

ssh_checks() {
	local phase="$1"
	check "$phase: Vagrant SSH (vagrant@testenv)" vagrant_ssh_ok
	check "$phase: monitor SSH (root@testenv via monitor)" monitor_ssh_ok
	echo "MANUAL $phase: console login on testenv (virsh list; virsh console <testenv domain>; log in as vagrant)"
}

# Build on monitor (same toolchain as the breaks), copy to testenv, run, remove.
selector_test() {
	# shellcheck disable=SC2016 # expanded on monitor/testenv, not here
	VG_TIMEOUT=600 vg ssh monitor -c '
		set -e
		cd /vagrant/go
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOFLAGS= GOTOOLCHAIN=local \
			go test -c -tags integration -o /tmp/selector_integration.test ./library/
		scp -q /tmp/selector_integration.test testenv:/tmp/selector_integration.test
		ssh -o BatchMode=yes testenv "CHAOS_SELECTOR_INTEGRATION=1 /tmp/selector_integration.test \
			-test.v -test.count=1 -test.run Integration; rc=\$?; rm -f /tmp/selector_integration.test; exit \$rc"
	'
}

# The break's init and operation_complete must both reach the monitor: operation_complete is
# sent after all damage is done, so it proves the report channel survived the break.
run_break_with_heartbeat() {
	local out
	out="$(VG_TIMEOUT=900 vg ssh monitor -c "cd /vagrant/go && timeout 600 go run . -break $BREAK" 2>&1)" || true
	printf '%s\n' "$out" | sed 's/^/    | /'
	grep -q 'Init message received' <<< "$out" && grep -q 'Operation_complete:' <<< "$out"
}

restore_testenv() {
	echo "Restoring testenv from snapshot '$SNAPSHOT'..."
	VG_TIMEOUT=900 vg halt testenv || VG_TIMEOUT=300 vg halt -f testenv
	VG_TIMEOUT=900 vg snapshot restore testenv "$SNAPSHOT"
	VG_TIMEOUT=900 vg up testenv
	check "after restore: Vagrant SSH" vagrant_ssh_ok
	check "after restore: monitor SSH" monitor_ssh_ok
}

on_exit() {
	if [[ "$BREAK_RAN" -eq 1 && "$RESTORE" -eq 1 ]]; then
		restore_testenv || FAILED=1
	elif [[ "$BREAK_RAN" -eq 1 ]]; then
		echo "testenv left broken (--no-restore). Restore with:"
		echo "  vagrant halt testenv && vagrant snapshot restore testenv $SNAPSHOT && vagrant up testenv"
	fi
	exit "$FAILED"
}

if [[ -n "$BREAK" ]] && ! vg snapshot list testenv 2> /dev/null | grep -qx "$SNAPSHOT"; then
	echo "refusing --run-break: testenv has no '$SNAPSHOT' snapshot to restore from" >&2
	exit 2
fi

ssh_checks "before"
if [[ "$FAILED" -ne 0 ]]; then
	echo "Lab is not healthy before the scenario; not continuing." >&2
	exit 1
fi

check "selector integration test on testenv" selector_test

if [[ -n "$BREAK" ]]; then
	trap on_exit EXIT
	BREAK_RAN=1
	check "break $BREAK: report-channel heartbeat (init + operation_complete)" run_break_with_heartbeat
	ssh_checks "after break"
fi

if [[ -z "$BREAK" ]]; then
	ssh_checks "after"
fi

exit "$FAILED"
