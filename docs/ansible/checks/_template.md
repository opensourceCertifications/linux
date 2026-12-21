# Check template: authoring a new validation check

Checks live in `ansible/checks/<name>_check.yml` and are auto-included by `ansible/checks.yml` (Play 2,
on testenv). They must be **read-only**, **find the state themselves** (no list of broken files is passed
in), and report through `library/write_check_summary.yml`.

## Naming

- File: `ansible/checks/<name>_check.yml`. Sub-tasks go in `ansible/checks/<name>/…` (not auto-included).
- Policy: `ansible/vars/<name>_policy.yml`.
- Facts: prefix everything with `<name>_`. All checks share one play's variable namespace.
- Results key: `<name>`.

## Skeleton

```yaml
---
# <name>_check.yml - <what healthy looks like; which break(s) this detects>

- name: Load <name> policy
  ansible.builtin.include_vars:
    file: "{{ playbook_dir }}/vars/<name>_policy.yml"

- name: Initialize <name> facts
  ansible.builtin.set_fact:
    <name>_failures: []
    <name>_checked: 0

# 1) Find what to check (find/stat/package_facts/command)
- name: Probe <thing>
  ansible.builtin.command:
    argv: [/usr/bin/true]          # replace with the real probe
  register: <name>_probe
  changed_when: false
  failed_when: false

# 2) Classify (record reasons, never fail here)
- name: Record probe failure
  ansible.builtin.set_fact:
    <name>_failures: "{{ <name>_failures + ['<reason>'] }}"
  when: (<name>_probe.rc | default(1)) != 0

# 3) Write summary
- name: Write <name> check summary to results
  ansible.builtin.include_tasks: "{{ playbook_dir }}/library/write_check_summary.yml"
  vars:
    check_name: <name>
    check_summary: >-
      {{
        {'status': 'FAIL' if (<name>_failures | length) > 0 else 'PASS',
         'checked': <name>_checked}
        | combine({'failures': <name>_failures} if (<name>_failures | length) > 0 else {})
      }}

# 4) Optional strict mode
- name: Fail in strict mode when <name> violations exist
  ansible.builtin.assert:
    that: (<name>_failures | length) == 0
    fail_msg: "<name> strict mode failed: {{ <name>_failures }}"
  when: <name>_strict_mode | default(false)
```

## Tips

- `changed_when: false` on every probe. Use `failed_when: false` and record the failure instead of stopping.
- Prefer `command`/`stat`/`find` over `shell`. If you need `shell`, start with `set -euo pipefail`,
  set `executable: /bin/bash`, and pass interpolated values through `| quote`.
- `monitor_address` is available (passed in from Play 2).
- Test both ways: PASS on a clean testenv, and FAIL after the matching break.
