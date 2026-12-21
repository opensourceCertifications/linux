# Runbook: operating the Ansible checks

## Quick start

From the repo root on the host:

```bash
vagrant ssh monitor -c 'cd /vagrant/ansible && ansible-playbook checks.yml'
cat ansible/results/testenv-results.yml
```

Prerequisites:
- Both VMs are up (`vagrant up`).
- `MONITOR_ADDRESS` is exported on monitor (from `/etc/environment`, set by provisioning).
- `ssh testenv true` works from monitor (root via the `testenv` alias).

## Run a single check

Play 2 includes every top-level `ansible/checks/*.yml`. To run one:

- Temporarily move the others out of `ansible/checks/`, **or**
- add `when: (item | basename) == '<name>_check.yml'` to the include task in `checks.yml` Play 2.

Revert afterwards. `-vvv` shows module output.

## Strict mode

`bootloader_policy.yml` and `command_integrity_policy.yml` have `<name>_strict_mode: false` (report only). Set it to `true` (or pass
`-e <name>_strict_mode=true`) to make the play fail when that check finds violations.

## Common problems

- **`MONITOR_ADDRESS environment variable must be set`**: you're in a shell that didn't load
  `/etc/environment`. Log in again or `export MONITOR_ADDRESS=192.168.56.10`.
- **`command not found: lsinitrd` / `grub2-editenv`**: Play 1 installs `dracut` and `grub2-tools`. Check that
  testenv can reach its repos.
- **command_integrity is slow**: tune `command_integrity_parallel_workers` and
  `command_integrity_executables_only` in `ansible/vars/command_integrity_policy.yml`.
- **time_sync FAIL on a clean box**: chrony may not have synced yet after boot. Wait, or check
  `chronyc tracking`.
- **Permission denied**: the checks expect root. With a non-root SSH user, add `become: true`.
