# Style guide and guardrails

> Status: **agreed with Aidan 2026-12-26.** Nothing in "Enforced by" exists yet unless it
> names a linter that already runs. The build order is in `plans/testing-framework.md`.

Every rule has an ID. Code review, commit messages, guardrail output and suppressions all refer to rules by ID.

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
   baseline. The check fails only when a file has **more** violations than its baseline. The baseline only goes down.
5. **Suppression is explicit and justified.** It must be in the code, next to the line, with the rule ID and a reason.
6. **Guardrails are tested like code.** Each one has fixtures it must flag and fixtures it must accept.

## Rule index

`Enforced by` values: `compiler`, `golangci:<linter>`, `ansible-lint:<rule>`, `shellcheck`, `shfmt`,
`guardrail` (custom, in `go/cmd/guardrails`), `hook` (pre-commit / commit-msg), `review`.

### TDD: test-driven development

| ID | Rule | Enforced by |
|---|---|---|
| TDD-01 | Write the failing test first, run it, and see it fail for the expected reason. Only then write the code. | review (the failing run is shown in the work report) |
| TDD-02 | A commit that changes non-test Go code in a package also changes a `_test.go` file in that package, unless the commit type is `refactor`, `docs`, `precommit` or `review`. | hook (commit-msg) |
| TDD-03 | Per-package statement coverage never goes down. New packages start at 80% or more. | guardrail (coverage ratchet) |
| TDD-04 | A bug fix starts with a test that reproduces the bug. | review |

### TST: tests

| ID | Rule | Enforced by |
|---|---|---|
| TST-01 | One behaviour per test or subtest. You can say what it proves in one sentence with no "and". Several asserts about one outcome are fine. | review |
| TST-02 | Name tests `Test<Unit>_<Behaviour>` (e.g. `TestCyclicJumble_RotatesContents`). Subtest names describe the case, not the process ("missing details.yml", not "error case 3"). | guardrail (name shape); review (meaning) |
| TST-03 | The same behaviour with different inputs is one table-driven test. | review |
| TST-04 | Expected values are written out or worked out another way, never computed by the code under test. | review |
| TST-05 | A test must be able to fail: some plausible wrong code would fail it. | review |
| TST-06 | Test through the function a caller uses. Test unexported helpers only when they have their own rules that are hard to reach otherwise. | review |
| TST-07 | Unit tests (no build tag) write only under `t.TempDir()`. They never use the network (except listeners on loopback port 0, `127.0.0.1:0` / `[::1]:0`), run `vagrant`/`ssh`/`scp`, read host system files, or sleep. | guardrail |
| TST-08 | Tests that need the VMs carry `//go:build e2e` (in `go/e2e/`) or `//go:build integration` (`*_integration_test.go`). | guardrail |
| TST-09 | Randomness and time are injected (an `io.Reader` for `crypto/rand`, a clock func), so tests are deterministic. | review |

### GO: Go code

| ID | Rule | Enforced by |
|---|---|---|
| GO-01 | Formatted with goimports, local imports grouped under `chaos-agent`. | golangci:goimports |
| GO-02 | `crypto/rand` only. `math/rand` and `math/rand/v2` are never imported. | golangci:depguard *(to add)*; golangci:gosec G404 |
| GO-03 | Every `#nosec` names the rule and gives a reason: `// #nosec G204 -- reason`. | guardrail |
| GO-04 | Every package and every exported identifier has a doc comment. `docs/go/**` is generated from them. | golangci:revive (exported, package-comments) |
| GO-05 | External commands use `exec.CommandContext`, never `exec.Command`, and never a shell (`sh -c`, `bash -c`). | guardrail |
| GO-06 | Errors are wrapped with context (`fmt.Errorf("...: %w", err)`). No `panic` outside tests and `main` packages' fatal startup. | golangci:errorlint *(to add)*; guardrail (panic) |
| GO-07 | Names are descriptive. Single-letter names are allowed only for method receivers, `i`/`j`/`k` loop indexes, `t`/`b`/`f` in tests, and `_`. | guardrail (baselined) |
| GO-08 | Lab IP addresses appear in one place only (currently they're hardcoded in `go/main.go`, which is baselined). Code gets them from configuration (`MONITOR_ADDRESS`, `TESTENV_ADDRESS`). | guardrail (baselined) |
| GO-09 | Cyclomatic complexity of 15 or less per function. | golangci:cyclop |
| GO-10 | Message statuses are typed constants (`library.StatusInit`, …), not string literals. | compiler (once the constants exist) |

### BRK: breaks

| ID | Rule | Enforced by |
|---|---|---|
| BRK-01 | A break is `go/breaks/{cheap,expensive}/<name>/`, holding exactly `<name>.go`, `<name>_test.go` and `details.yml`. | guardrail |
| BRK-02 | The break declares exactly `MonitorIP, MonitorPortStr string`, `MonitorPort int`, `EncryptionKey, Token string` at package level, with those types. | guardrail |
| BRK-03 | No `init()` function. `main()` consists of a single call to the library's break runner, which sends `init`, details and `operation_complete` on every path. *(target shape, after the entry-point refactor)* | guardrail (baselined until the refactor) |
| BRK-04 | No IP address, hostname or URL literals. The only network peer is `MonitorIP`. Nothing leaves the VM pair. | guardrail |
| BRK-05 | Never reference the lab's protected plumbing: the paths in the selector's denylist, `/root/.ssh`, and the report channel. The guardrail reads the list from the library (one source of truth), not its own copy. | guardrail |
| BRK-06 | `details.yml` is valid, and every `detected_by` names an existing check (`docs/testing.md`). | guardrail (`breakmeta validate`) |
| BRK-07 | `go/breaks/families.yml` is up to date with the family rules. | guardrail (`breakmeta families -check`) |
| BRK-08 | Break logic is a function of a root directory (or a filesystem interface), so it can be unit-tested under `t.TempDir()`. | review; TST-07 catches violations in tests |

### ANS: Ansible checks

| ID | Rule | Enforced by |
|---|---|---|
| ANS-01 | Check task files are read-only probes. Files under `ansible/checks/**` use only read-only modules (`command`/`shell` with `changed_when: false`, `stat`, `find`, `slurp`, `set_fact`, `assert`, `debug`, `include_tasks`, `include_vars`, …) plus `library/write_check_summary.yml`. | guardrail (module allowlist) |
| ANS-02 | `command`/`shell` probes have `changed_when: false`. | ansible-lint:no-changed-when |
| ANS-03 | Failures are recorded in buckets with `failed_when: false`. A check never stops the play with `ansible.builtin.fail`. | guardrail |
| ANS-04 | `checks/<x>_check.yml` writes its summary with `check_name: <x>`, and loads its policy from `vars/<x>_policy.yml`. | guardrail |
| ANS-05 | Every check is named in at least one break's `detected_by` (no orphan checks). | guardrail |
| ANS-06 | FQCN module names (`ansible.builtin.*`). | ansible-lint:fqcn |

**Checks are the marking system, not tests.** `ansible/checks.yml` Play 1 is grader setup. It may install packages
on testenv (`dracut`, `grub2-tools`, …) **by design**: testenv is kept as bare as possible, so the grader brings what
it needs. A break that stops the setup from working (a broken `dnf`, network or Python) is the candidate's problem
to fix, like any other damage (`docs/philosophy.md`). ANS-01 covers only the probes in `ansible/checks/**`.

### SH: shell

| ID | Rule | Enforced by |
|---|---|---|
| SH-01 | A `## ` doc header right after the shebang. | hook (`ensure_bash_header.sh`) |
| SH-02 | `set -euo pipefail` is the first command. | guardrail |
| SH-03 | shellcheck clean, shfmt `-i 0 -sr`. | shellcheck; shfmt |
| SH-04 | Follow `docs/bash/conventions.md`. | review |

### DOC: documentation

| ID | Rule | Enforced by |
|---|---|---|
| DOC-01 | `docs/go/**` is generated and current. Never edit it by hand. | hook (gomarkdoc) |
| DOC-02 | Every vocabulary value in the code (`touches.runtime`, `impacts`, `requires`) is documented in `docs/testing.md`, and every documented value exists in the code. | guardrail |
| DOC-03 | Docs don't mention things that were removed (`monitor/`, `monitor_logic.go`, VirtualBox, AES-GCM), except in notes that are explicitly about history. | guardrail (banlist) |
| DOC-04 | Docs describe what the code actually does. Candidates rely on the source and docs as the exam briefing (`docs/philosophy.md`). | review |

### GR: the guardrails themselves

| ID | Rule | Enforced by |
|---|---|---|
| GR-01 | A suppression has the form `guardrail:allow <ID> -- <reason>` (in a comment), on the line before or on the line it suppresses. A missing reason or an unknown ID is itself a violation. | guardrail |
| GR-02 | Every rule above marked `guardrail` has a registered check, and every registered check cites a rule ID in this file. | guardrail (contract test) |
| GR-03 | Every guardrail has at least one fixture it must flag and one it must accept. | guardrail (contract test) |
| GR-04 | Baseline counts only go down. `-update-baseline` lowers counts and never raises them. Raising a count is a hand edit, visible in review, with a reason in the commit message. | guardrail |

## Guardrails *(planned)*

```bash
cd go && go run ./cmd/guardrails                  # all rules, repo-wide; exit 1 on any new violation
cd go && go run ./cmd/guardrails -rule BRK-04     # one rule
cd go && go run ./cmd/guardrails -update-baseline # lower baseline counts after fixing violations
```

- **Runner:** `go/cmd/guardrails`. It runs every rule, prints findings sorted by rule ID, then path, then line
  (`BRK-04 go/breaks/cheap/x/x.go:42: IP literal "10.0.0.1": breaks may only talk to MonitorIP`), and finishes with a
  summary. It reports every finding, so one run shows the whole picture.
- **Go rules** are `golang.org/x/tools/go/analysis` analyzers (in `go/internal/guardrails/<rule>`), so they work on the
  parsed, type-checked code instead of regexes. They are tested with `analysistest` and `// want` fixtures.
- **Non-Go rules** (Ansible, shell, docs, repo layout, coverage) implement the same small interface:
  `ID() string`, `Doc() string`, `Run(repo) []Finding`. They are tested with fixture trees under `testdata/`.
- **Baseline:** `guardrails/baseline.yml` at the repo root, as `rule → path → count`. A count above the baseline fails,
  and a count below it prints a note to lower it.
- **Suppressions:** inline only (GR-01). No central allowlist file, so the reason sits next to the code it excuses.
- **Where they run:**
  - pre-commit (every commit)
  - commit-msg (TDD-02)
  - a Claude Code `Stop` hook, so an AI assistant can't finish with guardrails failing. The instructions in `CLAUDE.md` aren't a
    substitute for the check.
