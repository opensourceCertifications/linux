# Style guide

> Status: **agreed with Aidan 2026-12-26.** An "Enforced by" value names a tool only if it runs on this branch.
> Otherwise it is `review`.

Every rule has an ID. Code review, commit messages, guardrail output and suppressions all refer to rules by ID.

**Words.** A *check* is always an Ansible check: the Ansible (`ansible/checks/`) that checks testenv and marks the
exam at the end of the session. It is part of the lab. The scaffolding's are called *gates*, never checks.

## Principles

1. **A rule that matters is checked by a machine.** A rule that lives only in prose, or only in an AI assistant's
   instructions, gets broken. Every rule says how it's enforced. "review" means no machine check is possible yet,
   and that should be rare.
2. **Prefer the strongest existing tool.** In order: the compiler (types, constants), an existing linter's
   configuration (golangci-lint, ansible-lint, shellcheck, yamllint), and only then a custom guardrail. Custom guardrails are
   for this repo's own rules, which no general-purpose linter knows about.
3. **Guardrails are deterministic.** The same tree always gives the same findings in the same order. No network, no
   clock, no randomness, no dependence on the machine. They run in seconds, so they can run on every commit.
4. **Existing violations are baselined, not ignored.** When a rule is added, current violations are counted in a
   baseline. The guardrail fails only when a file has **more** violations than its baseline. The baseline only goes down.
5. **Suppression is explicit and justified.** It must be in the code, next to the line, with the rule ID and a reason.
6. **Guardrails are tested like code.** Each one has fixtures it must flag and fixtures it must accept.

## Rule index

`Enforced by` values: `compiler`, `golangci:<linter>`, `ansible-lint:<rule>`, `shellcheck`, `shfmt`,
`hook` (pre-commit), `review`.

### TDD: test-driven development

These rules cover the code of the lab itself (today, the Go code in `go/`). They don't cover the scaffolding
(`tools/`) or the agent configuration: those have their own method.

| ID | Rule | Enforced by |
|---|---|---|
| TDD-01 | Write the failing test first, run it, and see it fail for the expected reason. Only then write the code. A test that pins code which already exists (backfill before a refactor) can't fail first: instead it must fail once that code's body is removed. | review (the failing run is shown in the work report) |
| TDD-04 | A bug fix starts with a test that reproduces the bug. | review |

### GO: Go code

| ID | Rule | Enforced by |
|---|---|---|
| GO-01 | Formatted with goimports, local imports grouped under the module's own path (`chaos-agent` in `go/`). | golangci:goimports |
| GO-02 | `crypto/rand` only. `math/rand` and `math/rand/v2` are never imported. | golangci:depguard; golangci:gosec G404 |
| GO-03 | Every `#nosec` names the rule and gives a reason: `// #nosec G204 -- reason`. | review (no golangci-lint setting requires a reason after #nosec) |
| GO-04 | Every package and every exported identifier has a doc comment. `docs/go/**` is generated from them. | golangci:revive (exported, package-comments) |
| GO-05 | External commands use `exec.CommandContext`, never `exec.Command`, and never a shell (`sh -c`, `bash -c`). | golangci:forbidigo (`exec.Command`); the shell part is review |
| GO-06 | Errors are wrapped with context (`fmt.Errorf("...: %w", err)`). No `panic` outside tests and `main` packages' fatal startup. | review |
| GO-07 | Names are descriptive. Single-letter names are allowed only for method receivers, `i`/`j`/`k` loop indexes, `t`/`b`/`f` in tests, and `_`. | review |
| GO-08 | Lab IP addresses appear in one place only (today they are also hardcoded in `go/main.go` for the NTP setup). Code gets them from configuration (`MONITOR_ADDRESS`, `TESTENV_ADDRESS`). | review |
| GO-09 | Cyclomatic complexity of 15 or less per function. | golangci:cyclop |
| GO-10 | Message statuses are typed constants (`library.StatusInit`, …), not string literals. | compiler (once the constants exist) |

### BRK: breaks

| ID | Rule | Enforced by |
|---|---|---|
| BRK-02 | The break declares exactly `MonitorIP, MonitorPortStr string`, `MonitorPort int`, `EncryptionKey, Token string` at package level, with those types. | review |
| BRK-04 | No IP address, hostname or URL literals. The only network peer is `MonitorIP`. Nothing leaves the VM pair. The one exception is a read-only fetch of information from a remote address (for example `curl` of a public URL). | review |
| BRK-05 | Never reference the lab's protected plumbing: the paths in the selector's denylist (`go/library/file_selector.go`), `/root/.ssh`, and the report channel. | review |
| BRK-08 | Break logic is a function of a root directory (or a filesystem interface), so it can be unit-tested under `t.TempDir()`. | review |

### ANS: Ansible checks

| ID | Rule | Enforced by |
|---|---|---|
| ANS-01 | Check task files are read-only probes. Files under `ansible/checks/**` use only read-only modules (`command`/`shell` with `changed_when: false`, `stat`, `find`, `slurp`, `set_fact`, `assert`, `debug`, `include_tasks`, `include_vars`, …) plus `library/write_check_summary.yml`. | review |
| ANS-02 | `command`/`shell` probes have `changed_when: false`. | ansible-lint:no-changed-when |
| ANS-03 | Failures are recorded in buckets with `failed_when: false`. A check never stops the play with `ansible.builtin.fail`. | review |
| ANS-04 | `checks/<x>_check.yml` writes its summary with `check_name: <x>`, and loads its policy from `vars/<x>_policy.yml`. | review |
| ANS-06 | FQCN module names (`ansible.builtin.*`). | ansible-lint:fqcn |

**Checks are the marking system, not tests.** `ansible/checks.yml` Play 1 is grader setup. It may install packages
on testenv (`dracut`, `grub2-tools`, …) **by design**: testenv is kept as bare as possible, so the grader brings what
it needs. A break that stops the setup from working (a broken `dnf`, network or Python) is the candidate's problem
to fix, like any other damage (`docs/philosophy.md`). ANS-01 covers only the probes in `ansible/checks/**`.

### SH: shell

| ID | Rule | Enforced by |
|---|---|---|
| SH-01 | A `## ` doc header right after the shebang. | hook (`ensure_bash_header.sh`) |
| SH-02 | `set -euo pipefail` is the first command. | review |
| SH-03 | shellcheck clean, shfmt `-i 0 -sr`. | shellcheck; shfmt |
| SH-04 | Follow `docs/bash/conventions.md`. | review |

### DOC: documentation

| ID | Rule | Enforced by |
|---|---|---|
| DOC-01 | `docs/go/**` is generated and current. Never edit it by hand. | hook (gomarkdoc) |
| DOC-03 | Docs don't mention things that were removed (`monitor/`, `monitor_logic.go`, VirtualBox, AES-GCM), except in notes that are explicitly about history. | review |
| DOC-04 | Docs describe what the code actually does. Candidates rely on the source and docs as the exam briefing (`docs/philosophy.md`). | review |
