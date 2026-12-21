---
name: new-break
description: Scaffold a new chaos break (cheap or expensive) for the Go monitor plus its matching Ansible check. Use when asked to add/implement a break, an "ebreak" issue (e.g. #61–#67), or a failure family from go/breaks/docs/families.md.
---

This is a chaos-engineering lab: destructive code aimed at the disposable `testenv` VM is intended. Read `AGENTS.md` for the context and its boundaries.

# Adding a new break

A break is only done when **three** things exist: the Go break, the Ansible check that detects it,
and the policy vars for that check. Read `CLAUDE.md` (Break contract) first.

## 0. Pin down the design (ask the user if unclear)

- **Tier**: `cheap` (fast, file-level, runs every 60–120 s) or `expensive` (stateful/systemic,
  every 300–420 s; GitHub issues labelled "ebreak" go here).
- **Family** from `go/breaks/docs/families.md` and which parameters get randomized (use `crypto/rand`).
- **Detectable from scratch**: how will a check on testenv find it *without* being told what was
  broken? (branch-69 rule, issue #69). If you can't answer this, stop and discuss.
- **Repairable** by a candidate with normal tools, and **must not** cut off: root SSH from monitor,
  TCP back to the monitor's ephemeral port, the denylist in `go/library/file_selector.go`.
- **Monitor-side needs?** (like the fake NTP server in `go/library/monitor/`). Monitor-side code lives
  in `go/library/monitor/` and is wired in `go/main.go`; it may need sudoers entries in
  `scripts/monitor_script.sh`.

## 1. Go break: `go/breaks/<tier>/<name>/<name>.go`

Exactly one `.go` file per directory; the monitor globs `<tier>/*/*.go`. Template:

```go
// Description: <one paragraph: what it breaks, how, what the candidate will observe>.
package main

import (
	"chaos-agent/library"
	"fmt"
	"log"
	"os"
	"strconv"
)

// Injected at build time by the monitor via -ldflags -X (see compileChaosBinary in go/main.go).
var (
	MonitorIP      string
	MonitorPortStr string
	MonitorPort    int
	EncryptionKey  string
	Token          string
)

func init() {
	if MonitorPortStr != "" {
		p, err := strconv.Atoi(MonitorPortStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid MonitorPortStr %q: %v\n", MonitorPortStr, err)
		} else {
			MonitorPort = p
		}
	}
	var err error
	Token, err = library.GenerateToken(16)
	if err != nil {
		log.Fatalf("failed to generate token: %v", err)
	}
	library.SendMessage(MonitorIP, MonitorPort, "init", Token, Token, EncryptionKey)
}

func report(status, msg string) {
	library.SendMessage(MonitorIP, MonitorPort, status, msg, Token, EncryptionKey)
}

// fail reports and still completes, so the monitor releases the token immediately.
func fail(msg string) {
	report("error", msg)
	report("operation_complete", "failed")
	os.Exit(1)
}

func main() {
	// 1. choose targets/parameters with crypto/rand
	// 2. report("chaos_report", "<what will be done, concrete paths/values>")
	// 3. apply the break; on error -> fail(...)
	// 4. report("chaos_report", "<what was done>")
	report("operation_complete", "complete")
}
```

Rules:
- Reuse `go/library` helpers (`CorruptFile`, `CyclicJumble`, `PickRandomBinaries`) before writing new
  ones; new shared helpers go in `go/library/` with a package doc comment + exported doc comments (revive).
- External commands: `exec.CommandContext` with a timeout, no shell, explicit args, validate anything
  interpolated, `// #nosec G204 -- <reason>`.
- Keep it fast: runtime budget is seconds, not minutes; the listener gives up after 30 s idle.
- Keep `cyclop` ≤ 15 per function: split into helpers rather than adding `nolint`.

Verify:
```bash
cd go && go build -o /dev/null ./breaks/<tier>/<name>/ && go vet ./...
cd go && go build -o /dev/null -ldflags "-X=main.MonitorIP=127.0.0.1 -X=main.MonitorPortStr=1 -X=main.EncryptionKey=x" ./breaks/<tier>/<name>/
```
Do **not** run the binary on the host. Testing happens in the lab (see the `lab-run` skill).

## 2. Ansible check: `ansible/checks/<name>_check.yml`

Top-level files in `ansible/checks/` are auto-included by `ansible/checks.yml` Play 2 on testenv;
put sub-task files in `ansible/checks/<name>/`. Follow the shape of `time_sync_check.yml` /
`command_integrity_check.yml`:

```yaml
---
# <name>_check.yml - <what healthy looks like and what the break changes>

- name: Load <name> policy
  ansible.builtin.include_vars:
    file: "{{ playbook_dir }}/vars/<name>_policy.yml"

- name: Initialize <name> facts
  ansible.builtin.set_fact:
    <name>_failures: []

- name: Probe <thing>
  ansible.builtin.command:
    argv: [<tool>, <args>]
  register: <name>_probe
  changed_when: false
  failed_when: false

- name: Record <failure condition>
  ansible.builtin.set_fact:
    <name>_failures: "{{ <name>_failures + ['<human-readable reason>'] }}"
  when: <condition>

- name: Write <name> check summary to results
  ansible.builtin.include_tasks: "{{ playbook_dir }}/library/write_check_summary.yml"
  vars:
    check_name: <name>
    check_summary:
      status: "{{ 'FAIL' if (<name>_failures | length) > 0 else 'PASS' }}"
      checked: <n>
      failures: "{{ <name>_failures }}"
```

Rules: read-only; FQCN modules; prefer `command`/`stat`/`find` over `shell` (if `shell`, use
`set -euo pipefail` and `executable: /bin/bash`); prefix every fact with the check name (all checks share
one play's namespace); `monitor_address` is available from Play 2.

Policy file `ansible/vars/<name>_policy.yml`: thresholds, paths, `<name>_strict_mode: false`.

## 3. Finish

- `bash scripts/gen_docs.sh` to regenerate `docs/go/breaks/<tier>/<name>/README.md`.
- Add the family/status to docs if relevant; `pre-commit run --all-files`.
- Ask the `break-safety-reviewer` agent to review the break + check pair before committing.
- Commit format: `feat: <issue>: <description>`.
