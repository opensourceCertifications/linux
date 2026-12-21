# Ansible checks: overview

The checks run **after** a chaos session. They decide whether testenv has been returned to a
healthy, production-like state. They run from the monitor against testenv as root (through the
`testenv` alias in `~/.ssh/config`).

Design rule (issue #69): checks **find the current state themselves**. They do not receive a list of
broken files from the monitor. They check everything in their area, so a candidate who "fixes" the
wrong thing or breaks something else is caught too.

## Layout

```text
ansible/
├── checks.yml                          # entrypoint
├── checks/
│   ├── bootloader_check.yml            # kernels, initramfs, grub.cfg, grubenv, BLS, EFI; kernel currency
│   ├── bootloader/validate_*.yml       # per-class validators (included by bootloader_check)
│   ├── command_integrity_check.yml     # rpm -Vf over executables in /usr/bin,/usr/sbin,/bin,/sbin
│   ├── command_integrity/validate_*.yml
│   └── time_sync_check.yml             # chrony not tracking monitor; |offset| under threshold
├── library/
│   ├── write_check_summary.yml         # writes {check_name: check_summary} into /tmp/results.yml
│   └── append_to_results.yml           # older list-merge helper (unused by current checks)
├── vars/
│   ├── bootloader_policy.yml
│   ├── command_integrity_policy.yml
│   └── time_sync_policy.yml
└── results/                            # fetched results (gitignored)
```

The previous design (the monitor writes `ansible_vars.yml` / `work_items`, and checks verify only those paths)
is kept in `old_ansible/` for reference.

## Flow (`checks.yml`)

| Play | Hosts     | What it does                                                                                          |
|------|-----------|--------------------------------------------------------------------------------------------------------|
| 0    | localhost | Reads `MONITOR_ADDRESS` (asserts it's set) and adds host `testenv` to the in-memory inventory         |
| 1    | testenv   | Gathers facts, installs probe tools (`dracut`, `grub2-tools`, `file`, `dnf-plugins-core`), resets `/tmp/results.yml` |
| 2    | testenv   | Finds `ansible/checks/*.yml` (top level only, sorted) and `include_tasks` each one; passes `monitor_address` |
| 3    | testenv   | Fetches `/tmp/results.yml` → `ansible/results/testenv-results.yml`                                     |

## Results format

```yaml
---
bootloader:
  status: PASS
  checked: 9
command_integrity:
  status: FAIL
  checked: 1234
  corrupted: [/usr/bin/tar, ...]
time_sync:
  status: FAIL
  ...
```

Each check owns one top-level key. Extra keys hold failure lists or reasons, and appear only when non-empty.

## Adding a check

See [checks/_template.md](checks/_template.md). In short:

1. `ansible/vars/<name>_policy.yml` for thresholds, paths, and `<name>_strict_mode: false`.
2. `ansible/checks/<name>_check.yml` loads the policy, finds and probes the current state (read-only), collects
   failures, then includes `library/write_check_summary.yml` with `check_name` / `check_summary`.
3. Put sub-task files in `ansible/checks/<name>/`, because top-level files are auto-included.
4. Prefix every fact with the check name. All checks run in the same play, so facts share one namespace.
5. Confirm it reports **PASS on a clean testenv** and **FAIL after the matching break**.

See [runbook.md](runbook.md) for running and debugging.
