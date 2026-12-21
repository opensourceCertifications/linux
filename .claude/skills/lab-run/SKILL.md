---
name: lab-run
description: Bring up and operate the two-VM chaos lab (Vagrant/libvirt): start VMs, run the Go monitor, run a single break, run the Ansible checks, read results and logs, reset testenv. Use when asked to run, test, or debug a break or check end-to-end.
---

This is a chaos-engineering lab: destructive code aimed at the disposable `testenv` VM is intended. Read `AGENTS.md` for the context and its boundaries.

# Operating the lab

Everything destructive runs **inside the VMs**. Never execute a break binary on the host.
Ask before `vagrant destroy`, `vagrant up` on a fresh machine (long: box download + `dnf upgrade`),
or restoring a snapshot. Those discard state the user may care about.

## Bring-up / status

```bash
vagrant status                      # expect monitor + testenv "running (libvirt)"
vagrant up                          # provider: libvirt; mounts repo at /vagrant via virtiofs
vagrant ssh monitor -c 'printenv MONITOR_ADDRESS TESTENV_ADDRESS; go version; ansible --version | head -1'
vagrant ssh monitor -c 'ssh -o BatchMode=yes testenv true && echo ssh-ok'   # monitor → testenv as root
```

Provisioning: monitor generates `~/.ssh/id_ed25519`, writes `~/.ssh/config` (alias `testenv`, User root,
StrictHostKeyChecking yes), and runs `scripts/monitor_script.sh` (Go 1.24.5, Ansible in `~/.local`,
nftables + `sudo nft` drop-in). testenv picks up `monitor.pub` from `/vagrant_transfer`.

## Run the orchestrator

```bash
vagrant ssh monitor -c 'cd /vagrant/go && go run .'
```
Must run from `/vagrant/go` (the build guardrail requires `./breaks/...`). It loops forever; on branch 69
it runs one expensive break immediately, then cheap breaks every 60–120 s. It also starts the fake NTP
server (:9123) and nft redirect, which are torn down on clean exit only. After a Ctrl-C/kill, check
`sudo nft list tables` on monitor and delete `ip ntp_nat` if it was left behind.

Output to watch: `🎯 Selected test script`, `🚀 Init`, `🐛 Chaos Report`, `Operation_complete`, and
`⏰ No messages received in 30 seconds` (a break that never sent `operation_complete`, or failed to build).

## Run one specific break (debugging)

`main.go` has no flag for this. Simplest options:
1. Temporarily move the other break dirs out of the tier being tested, or
2. Build and run it by hand with a dummy receiver (reports will fail to send, which is fine for observing effects):
```bash
vagrant ssh monitor -c 'cd /vagrant/go && CGO_ENABLED=0 go build -o /tmp/b ./breaks/cheap/<name>/ && scp /tmp/b testenv:/tmp/b && ssh testenv /tmp/b'
```
Revert any temporary changes to `main.go` / directory layout afterwards and tell the user.

## Run the checks

```bash
vagrant ssh monitor -c 'cd /vagrant/ansible && ansible-playbook checks.yml'
cat ansible/results/testenv-results.yml        # on host (synced folder); gitignored
```
Each check writes `{<check_name>: {status: PASS|FAIL, checked: N, ...}}`. A healthy, untouched testenv
should be all PASS; if not, fix the check before trusting it against a break.
Debug one check: temporarily move other `ansible/checks/*_check.yml` aside, or run with
`-e` overrides / `--start-at-task`. `-vvv` for module output.

## Logs and evidence

- Monitor: `/tmp/chaos_reports.log` (every `chaos_report`/`error` message as JSON), `/tmp/break_tool`.
- testenv: `/tmp/break_tool`, `/tmp/results.yml` (+ `.~` backups), `journalctl -u chronyd`, `chronyc sources -v`.

## Resetting testenv

Breaks are destructive (e.g. corrupted `/boot/vmlinuz-*` means the next reboot fails). Options, least to most drastic:
repair by hand (`dnf reinstall <pkg>`, `chronyc online`, restart chronyd), restore a libvirt snapshot
(`vagrant halt testenv && vagrant snapshot restore testenv clean`; snapshots **must** be taken/restored
with the VM halted because virtiofs blocks live snapshots; a `clean` testenv snapshot exists as of 2026-12-21), or `vagrant destroy -f testenv && vagrant up testenv`.
After recreating testenv, refresh monitor's host key:
`ssh-keygen -R 192.168.56.11 && ssh-keyscan -H 192.168.56.11 >> ~/.ssh/known_hosts` (on monitor).
