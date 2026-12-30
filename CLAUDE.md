# CLAUDE.md

@AGENTS.md

> **Chaos lab:** destructive breaks aimed at the disposable `testenv` VM are the intended work here. See AGENTS.md.

> **Project stage:** in active development. One contributor (Aidan), no users. Don't spend effort on legacy,
> backwards compatibility, migration paths or other developers: change or delete freely. Debug output such as
> `main.go` printing the session private key is accepted for now.

## Terms

- **Agent configuration**: the files in this repo that tell Claude (or another coding agent) what the repo is, how it
  works and how to work in it:
  - `CLAUDE.md` and `AGENTS.md`;
  - everything under `.claude/` (skills, subagents, settings, hooks, rules);
  - docs written for the agent as much as for people (e.g. `docs/philosophy.md`, `style.md`, `testing.md`,
    `workflow.md`), and the `DOCS_INDEX.md`/`README.md` pointers to them;
  - tool config that steers agent sessions through hooks and lint (`.gitignore`, `.golangci.yml`,
    `.pre-commit-config.yaml`).

  "Agent configuration on <branch>" means that branch's version of these files and nothing else. It doesn't cover
  other repos (e.g. the reference scaffolding repo), user-level `~/.claude` or auto-memory unless Aidan names them.

- **Reference repo**: `/home/aidan/git/project/deterministic_copilot_wrapper`.

- **Scaffolding**: the machinery in the reference repo that takes a piece of planned work and delivers it as tested,
  committed code with as little hand-holding as possible. It is:
  - the **driver**: the loop that is started (`until_slice_driver.py`, which grew out of
    `until_next_from_order_31.75.claude.py`). It picks the next slice, runs each step as a Claude session, and stops
    or asks when something fails;
  - the **Until ticket type**: the steps a slice goes through (plan, review, run, verify, commit, …) and the gates
    between them;
  - the **prompts and templates** each step's session is given;
  - the **gates** that don't take the model's word (contract-language linter, PlanCheck, read-back, witness and the
    others). The scaffolding never calls them checks: a check is always an Ansible check;
  - the **research gate** before the loop starts, and the process for changing the scaffolding itself (spikes,
    `/scaffold-change`);
  - the reference repo's **agent configuration** that its sessions depend on (`.claude/rules`, its skills, and the
    pipeline parts of its `AGENTS.md`);
  - the **upcoming updates** logged in `conductor/plans/plan-contract-language-and-witness.md`, which is being worked
    on now. Their code is unproven, but the concepts are sound and are part of the scaffolding to replicate.

## Scope and proportion (this outweighs general best practice)

- **Where it runs.** The scaffolding (the driver, its gates and Until) runs on Aidan's one host. The
  lab runs in the two VMs this repo builds and fully controls (AlmaLinux 9, libvirt). Build for exactly that, as it
  is today: not other distributions, hosts, users or scale.
- **Leave room, don't build for it.** Don't bake this host into the code: no absolute host paths, usernames or
  machine-only assumptions. Use repo-relative paths, the environment, or a single config value, so a later move is
  cheap. Portability beyond that isn't a goal yet.
- **Check, don't ask.** When a what-if comes up (a symlink, another OS, a missing tool), check whether it's true on
  this host and these VMs. If it isn't, drop it, with at most one line in a report. Ask Aidan only about things that
  are true here and need his decision.
- **Depth is for finding, not for building.** Investigate and verify thoroughly. Build only what the current need
  requires: no flag, option, format, interface or config that nothing uses yet.
- **Tripwires: stop and ask Aidan when** a fix needs a second round of fixes on the same thing, or a solution is
  bigger than the problem it solves.

Linux chaos-engineering certification lab. Two AlmaLinux 9 VMs (Vagrant + **libvirt**):

- **monitor** (`192.168.56.10`): runs the Go orchestrator (`go/main.go`) and Ansible.
- **testenv** (`192.168.56.11`): the candidate's machine. Breaks run here as root.

The monitor periodically picks a random **break**, compiles it with per-run secrets baked in,
copies it to testenv, runs it, and collects encrypted progress reports. After the session,
Ansible **checks** whether the candidate repaired testenv.

## Layout

```
go/                      Go module "chaos-agent" (go 1.24, toolchain 1.24.5)
  main.go                monitor: scheduler, listener, compile+scp+ssh, fake NTP setup
  breaks/cheap/<name>/   one `package main` file per break dir; run every 60–120 s
  breaks/expensive/<name>/  run every 300–420 s (and once at startup on branch 69)
  breaks/docs/           break-family catalog (families.md) — design reference
  library/               shared code linked into breaks: CorruptFile, CyclicJumble,
                         PickRandomBinaries (+ denylist), SendMessage/EncryptMessage
  library/ssh/           GenerateKeys (NaCl box keypair, base64)
  library/types/         ChaosMessage, FileMeta
  library/monitor/       monitor-only: fake NTP server + nftables redirect (needs sudo nft)
ansible/                 post-session checks (branch 69 layout)
  checks.yml             entrypoint: Play0 bootstrap → Play1 init /tmp/results.yml →
                         Play2 include every checks/*.yml → Play3 fetch to ansible/results/
  checks/<x>_check.yml   top-level check, auto-discovered (only top-level files are included)
  checks/<x>/            sub-task files for that check (not auto-included)
  vars/<x>_policy.yml    per-check policy, loaded by the check via include_vars
  library/write_check_summary.yml   writes {check_name: {status, checked, ...}} into results
scripts/                 monitor_script.sh (VM provisioning), gen_docs.sh, ensure_bash_header.sh
docs/                    hand-written docs + gomarkdoc output under docs/go/ (generated)
Vagrantfile              libvirt, virtiofs mounts: repo → /vagrant, ./transfer → /vagrant_transfer
```

## How a chaos cycle works (`runChaosCycle` in go/main.go)

1. `pickRandomFile(dir)` globs `dir/*/*.go`: **one directory per break, one .go file in it.**
   A `.go` file directly in `breaks/cheap/` or nested deeper is never picked.
2. Fresh NaCl box keypair; TCP listener on an ephemeral port on `0.0.0.0`.
3. `go build` with `-ldflags -X=main.MonitorIP=… -X=main.MonitorPortStr=… -X=main.EncryptionKey=<pubkey b64>`,
   restricted env (`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOFLAGS= GOTOOLCHAIN=local`), output `/tmp/break_tool`.
   The source path must be under `./breaks/` — **run the monitor from `go/`**.
4. `scp`/`ssh` using `~/.ssh/config` host alias `testenv` (User root) → runs `/tmp/break_tool`.
5. Listener decrypts frames (`uint32 BE length` + base64(`box.SealAnonymous`) + `\n`), JSON `ChaosMessage{status,message,token}`.
   Listener closes after 30 s with no connection, or once every `init` token has an `operation_complete`.

## Break contract (every break must follow this)

- `package main`, alone in `go/breaks/{cheap,expensive}/<name>/<name>.go`, imports `chaos-agent/library`.
- Declare exactly: `MonitorIP, MonitorPortStr string; MonitorPort int; EncryptionKey, Token string`.
  Missing vars → `-X` silently does nothing; using undeclared ones → compile error that kills every cycle
  of that tier (this happened with `expensive/time` on branch 69).
- `init()`: parse `MonitorPortStr` → `MonitorPort`, `Token = library.GenerateToken(16)`, send `init` (message = token).
- Report with `library.SendMessage(MonitorIP, MonitorPort, status, msg, Token, EncryptionKey)`.
  Statuses: `init`, `chaos_report`, `error` (both appended to `/tmp/chaos_reports.log` on monitor),
  `general`, `operation_complete`. (The old `variable`/`BrokenFiles` message is gone: checks find state themselves.)
- **Always** send `operation_complete` on every exit path, including failures; otherwise the monitor waits for the 30 s timeout.
- Use `crypto/rand` only (gosec + repo convention); never `math/rand`.
- Must not destroy the lab's plumbing: the files behind root SSH from monitor and the candidate's route to root
  (the denylist in `library/file_selector.go`, plus `/root/.ssh`) and the report channel code. Cutting connectivity
  (network, firewall, DNS) is allowed even though it cuts monitor SSH and reports until the candidate repairs it;
  see AGENTS.md.
- Every break needs a matching Ansible check that can detect it from scratch (branch 69 design: checks
  discover state themselves; they do not receive a list of broken files).

## Commands

```bash
# Go (always from go/ — module root)
cd go && go build ./... && go vet ./...
cd go && golangci-lint run --config=../.golangci.yml ./...   # v2 config; not installed on host by default
cd go && go build -o /dev/null ./breaks/cheap/<name>/        # compile-check one break
bash scripts/gen_docs.sh                                       # regenerate docs/go/** (gomarkdoc)

# Lint everything the way CI/pre-commit does
pre-commit run --all-files

# Lab
vagrant up                                                     # libvirt provider
vagrant ssh monitor -c 'cd /vagrant/go && go run .'            # orchestrator (loops forever; Ctrl-C cleans up)
vagrant ssh monitor -c 'cd /vagrant/go && go run . -break cheap/file_swap'   # run one break once, then exit
vagrant ssh monitor -c 'cd /vagrant/ansible && ansible-playbook checks.yml'
```

## Conventions

- Commit messages: `<type>: <issue/branch>: <description>`, e.g. `feat: 69: adding in time check`.
  Types seen: feat, fix, refactor, docs, review, precommit. Branch names are the issue number.
- Go lint: golangci-lint v2 with gosec, revive (exported, package-comments), cyclop (max 15), gocritic (many tags),
  depguard (no `math/rand`, GO-02) and forbidigo (no `exec.Command`, GO-05). Rules: `docs/style.md` (GO-*).
  Annotate justified gosec exceptions inline (`// #nosec G204 -- reason`), as existing code does.
- Shell: must start with a `## ` doc header after the shebang (`scripts/ensure_bash_header.sh`),
  `set -euo pipefail`, shfmt with tabs (`-i 0 -sr`), shellcheck clean. See `docs/bash/conventions.md`.
- YAML: Prettier is the formatter; yamllint (`.yamllint`) + ansible-lint must pass. FQCN modules
  (`ansible.builtin.*`), `changed_when: false` on probes, `failed_when: false` + bucket instead of fail.
- Checks are the **marking system**, not tests. Check task files (`ansible/checks/**`) are read-only probes. `checks.yml`
  Play 1 installs grader packages on testenv by design (testenv stays bare). Remediation (if ever) goes in separate files.
  Rules: `docs/style.md` (ANS-*).
- `docs/go/**` is generated — edit Go doc comments instead, then run `scripts/gen_docs.sh`.

## Delivery workflow

`plans/` is gitignored: local working notes, never committed. In interactive sessions, Aidan commits.

**Nothing private goes into Until.** Until keeps its data in git refs (`refs/until/*`) and syncs them to `origin`,
which is the public GitHub repository, and `.gitignore` can't exclude refs. Every Ticket, Job note, question and
answer is public. Never put secrets, keys, tokens, personal details or the contents of files outside the repository
into Until; point to files under `plans/` by path.

## Gotchas

- Docs before Dec 2026 referenced `monitor/`, `monitor_logic.go`, VirtualBox and AES-GCM. All gone:
  code is `go/main.go`, provider is libvirt, crypto is NaCl sealed boxes.
- `go/main.go` on branch 69 hardcodes the monitor/testenv IPs for NTP setup and runs one expensive
  break unconditionally at startup (debug `ASDF` prints).
- `go build` inside `go/` writes a `go/chaos-agent` binary (gitignored). Never commit build outputs.
- Expensive time break needs the monitor's `sudo nft` (sudoers drop-in from monitor_script.sh) and
  the fake NTP server on :9123 redirected from :123.
- Never run breaks on the host. They are destructive by design (overwrite /boot, /usr/bin).
- There is no `go.work`, and there must not be one: the monitor runs `go build` inside `go/` without setting
  `GOWORK`, so a workspace file above `go/` would change that build. A second Go module (such as the scaffolding)
  stays separate. If it needs an application package, its `go.mod` gets `require chaos-agent v0.0.0` plus
  `replace chaos-agent => ../go`, and that package must be outside `go/internal/`.
