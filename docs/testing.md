# Testing

> Status: **design, not built yet.** The build order is in `plans/testing-framework.md`. Sections marked
> *(planned)* describe code that doesn't exist yet.

This lab is developed test-first. The rules for writing tests (TDD-*, TST-*) and the guardrails that enforce them
are in `docs/style.md`. There are two layers of tests:

| Layer | Runs on | Command | Covers | Speed |
|---|---|---|---|---|
| Unit | the host | `cd go && go test ./...` | `library/`, `main.go`, break logic run against `t.TempDir()`, `details.yml` validation, the scheduler, family assignment | seconds |
| E2E *(planned)* | the host, driving both VMs over Vagrant | `cd go && go test -tags e2e -timeout 0 ./e2e/...` | the break contract on real VMs: every break runs, really breaks testenv, changes only what it declares, and its check catches it | minutes |

Unit tests are for the red-green-refactor loop. E2E tests answer the one question unit tests can't:
does this break work on AlmaLinux 9, and does its Ansible check catch it?

There is also `scripts/selector_integration.sh` (`//go:build integration`), a read-only test of the file
selector on testenv. It comes before this design; the E2E harness will replace it eventually.

## Test doctrine

> Status: **draft for Aidan's review** (2026-12-26). The rules with IDs (TDD-*, TST-*) live in `docs/style.md`;
> this section says how to apply them here. Where it proposes a change to an agreed rule, it says so.

### What a good test is in this repo

A test exists to fail when the code does the wrong thing. Everything below follows from that.

- **Behaviour, not implementation.** Test what a caller can observe: return values, errors, files written under
  the root it was given, messages sent. Don't assert which helpers were called or in what order (TST-06).
- **Standard library only.** `testing`, `t.Run` subtests, `t.Helper`, `t.Cleanup`, `t.TempDir`, `t.Setenv`.
  No assertion or mocking frameworks. Compare with `==`, `slices.Equal`, `maps.Equal`, `reflect.DeepEqual`, and
  `errors.Is`/`errors.As` for errors (never compare error strings unless the message *is* the contract).
- **Go-style failure messages:** `t.Errorf("CorruptFile(%q) changed %d bytes, want %d", path, got, want)`: the call,
  what came back, what was wanted. `t.Fatalf` only when the rest of the test can't run.
- **Table-driven when the behaviour is the same and only inputs differ** (TST-03), with one `t.Run` per row named
  for the case (TST-02). Different behaviours are different tests, not rows with a `wantErr` switch that changes
  what's checked.
- **Fakes, not mocks.** Where code shells out, reads the clock or the RNG, or uses the network, the dependency is an
  interface or func value defined **by the consumer**, and the test passes a small hand-written fake. Production
  wiring passes the real thing. Typical seams here: a command runner (`go build`, `scp`, `ssh`, `nft`, `chronyc`),
  `io.Reader` for randomness (TST-09), `func() time.Time` for the clock, a root directory for the filesystem (BRK-08).
- **`package x_test` (black box) by default.** Use the internal package only when TST-06 allows it: an unexported
  helper with rules of its own that are hard to reach through the public function.
- **Fuzz anything that parses untrusted bytes** (`FuzzXxx`): the report-channel frame decoder, `details.yml`,
  the slice plan parser. Seed corpus in `testdata/fuzz/`. Fuzz runs are not part of `go test ./...`; the seed
  corpus is.
- **Golden files** in `testdata/` for large structured output (generated `families.yml`, inventory output), with a
  `-update` flag to rewrite them. A golden diff is reviewed like code.
- **`Example` functions** for exported API whose use isn't obvious. They're documentation that is compiled and checked.
- **Flags every run uses:** `go test -race -shuffle=on ./...`. `-shuffle` catches tests that depend on each other;
  `-race` catches the listener and token bookkeeping in `main.go`. `-count=1` when the cache must be bypassed.
- **No sleeps, no retries, no "flaky" label.** A test that fails sometimes is a bug in the test or the code, and it's
  fixed before anything else is merged.

### What "tested" means for each kind of code

| Kind of code | Unit test (host) | Only provable on the VMs (E2E) |
|---|---|---|
| Pure logic in `library/` (selector, jumble, corrupt) | the full behaviour, against a tree under `t.TempDir()`, with a seeded `io.Reader` for randomness. Prefer properties over exact bytes: "the files are a permutation of the originals", "size unchanged, N bytes differ" | that the default policy is right for the real AlmaLinux 9 layout |
| Report channel (`EncryptMessage`, `SendMessage`, the monitor's frame decoder) | round trip encrypt → frame → decode; tampered, truncated and oversize frames rejected; fuzzed decoder. In-memory via `net.Pipe` | messages arrive from testenv to monitor |
| Monitor orchestration (`main.go`) | the decisions: break resolution, token accounting (`init` ↔ `operation_complete`), listener close rules, interval bounds, the exact `go build` argv and env. Exec goes through a runner fake. Compiling a break on the host **is** allowed (compiling isn't running) | the whole loop: compile → scp → ssh → reports |
| Break logic (`breaks/**`) | the damage function against a root under `t.TempDir()` (BRK-08); that every break compiles with the five `-X` vars; that its `details.yml` validates | that it really breaks testenv, changes only what it declares, and its check catches it |
| Break `init()` / `main()` | nothing: they're one-line wiring (see "Break entry point") | covered by every E2E run |
| Monitor-side system code (`library/monitor` nft, fake NTP) | packet building with an injected clock; the nft command list via a runner fake | the redirect really works on monitor |
| Ansible checks | not unit-tested. Static: ansible-lint and the ANS-* guardrails | PASS on a clean snapshot, FAIL after its break: the check pair is the test |
| Shell scripts | shellcheck, shfmt and the SH-* guardrails. A script with branching logic worth testing is a sign it should be Go | provisioning is exercised by every snapshot build |
| Generated files (`docs/go/**`, `families.yml`) | a test that regenerating gives the same bytes | — |

**Loopback listeners (TST-07, agreed 2026-12-26):** unit tests may listen on loopback port 0 (`127.0.0.1:0`,
`[::1]:0`) and connect to that listener. That's the idiomatic Go pattern (`net/http/httptest` does it), it's hermetic,
and it's the only honest unit test of the report listener and the fake NTP socket. Any other address or fixed port is
still forbidden.

### How tested is a function: grades

The research ledger (`plans/71/research.md`) grades every function. The first three grades are decided by a
script, not by judgement:

| Grade | Meaning | Decided by |
|---|---|---|
| T0 | no test runs it | coverage: 0 statements hit |
| T1 | tests run it but nothing checks it | coverage > 0, but the **body-removal mutant survives**: replace the body with zero-value returns (via `go test -overlay`, the tree is never edited) and every test still passes |
| T2 | some test checks it | the body-removal mutant is killed; the ledger names the tests that killed it |
| T3 | pinned | T2, plus each behaviour in its doc comment has a test that fails on a plausible wrong version (TST-05). Judgement, with evidence (`file:line` of each test) |

A refactor may only start on code that is T2 or better for the behaviour it must keep. Code below that gets
pinning tests first.

### What to do with an existing test

| Finding | Action | Needs Aidan |
|---|---|---|
| meets every TST rule | keep | no |
| only the name breaks TST-02 | rename | no |
| tests more than one behaviour (TST-01) | split | no |
| several tests, same behaviour, different inputs (TST-03) | merge into one table | no |
| can't fail (TST-05), computes its own expected value (TST-04), or tests an implementation detail (TST-06) | rewrite | no |
| breaks TST-07/08/09 (host files, network, sleep, real randomness) | rewrite behind a seam, or move to the right build tag | no |
| duplicates another test exactly, or tests code that's being deleted | delete | **yes** |

## Safety rules for tests

- **Unit tests never touch the real filesystem outside `t.TempDir()`.** Break logic takes a root directory
  (or a filesystem interface) as a parameter, so a test runs it against a temporary tree. A unit test
  that writes to `/boot`, `/usr` or `/etc` on the host is a bug.
- **Unit tests never run a break binary** or call `main()`/`init()` of a break package for real. A break's
  `init()` must not do anything at all (no network, no file access): see "Break entry point" below.
- **The E2E harness runs on the host and only shells out to `vagrant`.** Breaks run on testenv,
  delivered by the monitor exactly as in production. The harness refuses to start if the hostname is
  `monitor` or `testenv`.

## Coverage

```bash
cd go
go test -coverprofile=cover.out -coverpkg=./... ./...
go tool cover -func=cover.out     # per function
go tool cover -html=cover.out     # per line
```

`-coverpkg=./...` counts code in every package that any test runs, not only the package under test.
Coverage from real break runs on testenv *(planned)*: the E2E harness builds breaks with `-cover`, sets
`GOCOVERDIR` on testenv, copies the counters back and merges them with `go tool covdata`.

`go test` caches results based on the contents of each package and its dependencies, so after an edit
`go test ./...` only re-runs packages that changed.

## Break metadata: `details.yml`

Every break directory holds exactly one `.go` file and one `details.yml`:

```
go/breaks/cheap/file_swap/
  file_swap.go
  details.yml
```

`details.yml` describes **what the break does**, in terms a machine can check: what it changes, what
shared infrastructure it can damage, what it needs, and which check must catch it. It does **not** hold
the family: families are derived from it (see "Families").

A break doesn't have to be run to read its details: scripts, the scheduler and the tests read the YAML
directly. The break embeds the same file (`//go:embed details.yml`), so there is one source of truth
and the binary can report its details to the monitor.

### Format (schema 1)

```yaml
# go/breaks/cheap/file_swap/details.yml
schema: 1

# One or two sentences: what the break does and what the candidate will notice.
summary: >-
  Picks random executables under /usr/bin and /usr/sbin and rotates their contents, so each
  command runs a different program.

# Ansible checks that must report FAIL after this break. Names are the check_name each
# ansible/checks/<x>_check.yml writes to results.yml. At least one.
detected_by:
  - command_integrity

# Everything the break may change on testenv. The E2E fingerprint diff fails the test if the
# break changes anything not covered here. Declare the widest scope the break can reach (for a
# random break, everything it could pick), not just what one run happened to change.
touches:
  files: # absolute globs; * = within one path segment, ** = any depth
    - /usr/bin/**
    - /usr/sbin/**
  units: [] # systemd unit names whose files, enablement or state may change
  runtime: [] # in-memory state, from the runtime vocabulary below

# Shared infrastructure the break can damage, from the impacts vocabulary below. Empty means
# "only what touches lists is affected".
impacts: []

# Monitor-side services the break needs to work. The harness checks they are running.
requires: []

# none: the checks can see the damage on the running system.
# required: the damage only shows after testenv reboots, and the E2E test must reboot it.
reboot: none
```

Rules (enforced by unit tests *(planned)*):

- Every break directory has a `details.yml`, and it parses with no unknown keys.
- `schema` is `1`. `summary` is not empty.
- Every `detected_by` name is the `check_name` of an existing `ansible/checks/*_check.yml`.
- Every `touches.files` entry is absolute and is a valid glob. `runtime`, `impacts` and `requires` use only the
  vocabularies below.
- `touches` is not entirely empty (a break that changes nothing isn't a break).

### Runtime vocabulary (`touches.runtime`)

| Value | Meaning |
|---|---|
| `chrony_sources` | chronyd's live source list or source state (`chronyc add/offline/delete`) |
| `nft_ruleset` | the live nftables ruleset |
| `routes` | routing tables, rules or neighbour entries |
| `mounts` | the live mount table (remounts, new mounts) |
| `sysctl:<key>` | one kernel parameter, e.g. `sysctl:net.ipv4.ip_forward` |
| `kernel_modules` | loaded modules |
| `selinux_mode` | enforcing/permissive state |
| `selinux_booleans` | SELinux booleans |
| `processes` | long-running processes the break starts or kills |

Add a value here, to the validator and to the fingerprint tool at the same time.

### Impacts vocabulary (`impacts`)

An impact is shared infrastructure that the break's damage can reach beyond its own files. **Exclusive**
impacts can break the grading path itself (SSH, Ansible, the disk it writes to), so a break with one always
runs alone on a fresh snapshot.

Damaging the grading path is **intended** (see `docs/philosophy.md`): the candidate must repair it or fail.
So for a break that declares an exclusive impact, "the checks couldn't run" or "testenv was unreachable" is an
expected E2E outcome (`grader_blocked`), not a test failure. For any other break, it's a failure.

| Value | Damages | Exclusive |
|---|---|---|
| `ssh` | monitor→testenv root SSH, Vagrant SSH, scp delivery | yes |
| `report_channel` | the TCP report channel back to the monitor (breaks must never do this; listed so the validator can reject it) | yes |
| `ansible_python` | the Python that Ansible modules run on testenv (`/usr/bin/python3*`, `/usr/lib64/python3*`) | yes |
| `package_db` | rpm/dnf: the rpm database, `rpm`, `dnf` (checks use `rpm -V`; `checks.yml` Play 1 installs packages) | yes |
| `dynamic_linking` | the loader, libc, `ld.so.preload`, `ld.so.cache`: every new process | yes |
| `network` | testenv's connectivity on the lab network or DNS | yes |
| `tmp` | `/tmp` semantics or space (the harness and Ansible write there) | yes |
| `disk_space` | free space or inodes on any filesystem | yes |
| `process_limits` | FD, NPROC, cgroup memory/CPU limits that slow or fail new work | yes |
| `clock` | a clock offset large enough to break TLS/dnf (more than a few seconds) | yes |
| `selinux` | labels or policy that change what any process may do | no |
| `systemd` | PID 1 defaults, the default target, global drop-ins | no |
| `auth` | logins, PAM, accounts (never the lab's own: root key SSH and the denylist stay intact) | no |

A non-exclusive impact conflicts only with other breaks that declare the same impact.

### Examples

```yaml
# go/breaks/expensive/time/details.yml
schema: 1
summary: >-
  Adds the monitor as the preferred chrony source and takes the real sources offline, so
  testenv follows the monitor's fake (skewed) NTP server. In memory only: gone after chronyd restarts.
detected_by: [time_sync]
touches:
  files: []
  units: []
  runtime: [chrony_sources]
impacts: [] # the fake server skews by at most ±2 s: not enough to count as `clock`
requires: [fake_ntp]
reboot: none
```

```yaml
# go/breaks/cheap/broken_boot_loader/details.yml
schema: 1
summary: >-
  Corrupts one of the kernel images, initramfs images, grub.cfg, grubenv or a BLS entry under /boot.
detected_by: [bootloader]
touches:
  files:
    - /boot/vmlinuz-*
    - /boot/initramfs-*.img
    - /boot/grub2/grub.cfg
    - /boot/grub2/grubenv
    - /boot/loader/entries/*.conf
  units: []
  runtime: []
impacts: []
requires: []
reboot: none # the bootloader check inspects the files; no reboot needed to detect it
```

### Monitor dependencies (`requires`)

| Value | Meaning |
|---|---|
| `fake_ntp` | the monitor's fake NTP server on :9123 and the nft redirect from :123 (`startFakeNTP` in `go/main.go`) |

Breaks never change the monitor. Monitor-side services like these belong to the orchestrator: it starts
them and tears them down.

## Break entry point

A break's `init()` currently parses the port and sends the `init` message. That runs in `go test` too,
so it gets in the way of testing. The target shape *(planned)*:

- `init()` does nothing (or isn't there).
- `main()` calls `library.Begin(...)` (parses the port, generates the token, sends `init`), then calls the
  break's logic function, then `library.Complete(...)`.
- The logic is a plain function such as `swap(root string, files []string) error` that tests can run
  against `t.TempDir()`.

## Families

A family is a category of break (e.g. bootloader corruption, chrony skew). It is used for documentation, reporting
and the exam blueprint. It is **not** used to schedule tests (that uses `touches` and `impacts` directly; see
below), so a disputed family label can never cause a wrong test result.

- Catalogue: `go/breaks/docs/families.md` (every family, implemented or not).
- Rules *(planned)*: `go/breaks/docs/family_rules.yml`, an ordered list:

  ```yaml
  - family: bootloader_corruption
    match:
      files: ["/boot/**"]
  - family: command_integrity
    match:
      files: ["/usr/bin/**", "/usr/sbin/**"]
  - family: chrony_skew
    match:
      runtime: [chrony_sources]
  ```

  A break gets the family of the **first** rule whose `match` overlaps its `touches` (the same overlap
  test the scheduler uses). No match is an error, so adding a new kind of break forces a new rule.
- Output *(planned)*: `go/breaks/families.yml`, generated by `go run ./cmd/breakmeta families` and committed:

  ```yaml
  # Generated by `go run ./cmd/breakmeta families`. Do not edit.
  cheap/broken_boot_loader: bootloader_corruption
  cheap/command_corrupt: command_integrity
  cheap/file_swap: command_integrity
  expensive/time: chrony_skew
  ```

  A unit test regenerates it in memory and fails if the committed file is out of date.

## E2E tests *(planned)*

### Snapshots

- Each VM has one clean snapshot, named `clean-<hash>`. `<hash>` is the first 8 hex characters of the
  SHA-256 of everything that shapes a freshly provisioned VM: `Vagrantfile`, `scripts/monitor_script.sh`
  and the box name and version. The repo itself doesn't count: it's mounted live over virtiofs.
- At startup the harness:
  1. If both `clean-<hash>` snapshots exist: halts both VMs, restores them, boots them.
  2. Otherwise: `vagrant destroy -f`, `vagrant up`, halt, `vagrant snapshot save` both, deletes stale
     `clean-*` snapshots, boots them.
- libvirt can't snapshot or restore a VM that has virtiofs mounts while it's running, so every save and
  restore is halt → snapshot → up. A restore takes about a minute, which is why tests are batched.
- The older snapshot named `clean` (used by `scripts/selector_integration.sh`) is left alone.

### Batching

Restoring after every break would be too slow with a large library, so several breaks share one
testenv between restores. Two breaks **conflict** (can't share a testenv) when any of these hold:

1. Their `touches.files` overlap. Two globs overlap if the literal prefix of one (everything before its
   first `*`, `?` or `[`) is a prefix of the other's literal prefix. This is conservative: it can report a
   conflict that doesn't exist, which only costs time.
2. They share a `touches.units` or `touches.runtime` entry.
3. They share an `impacts` entry.
4. Either has an exclusive impact, or `reboot: required`. Such a break conflicts with everything.

The scheduler sorts breaks by `<tier>/<name>`, then assigns each one to the first batch it doesn't
conflict with (a deterministic greedy colouring). The same breaks always give the same batches.

### What each batch checks

```
restore testenv
run checks                      → baseline: every check must be PASS (a FAIL here is a false positive).
                                  This also installs the grader's packages (checks.yml Play 1), so it must
                                  run before the first fingerprint, or those installs show up as changes.
for each break B in the batch:
  fingerprint testenv           → F0
  run B through the monitor     → must send init and operation_complete, no error status
  fingerprint testenv           → F1
  assert: F1 − F0 ⊆ B.touches   (B changed nothing it didn't declare)
  run checks
  assert: the checks in B.detected_by went PASS → FAIL, and no other check changed
```

If some other check also changes, the result is marked **interference**. The break is re-run alone on a fresh
snapshot at the end of the run, so a real bug can be told apart from a batching problem.

### Fingerprint

A read-only tool *(planned: `go/cmd/fingerprint`)* copied to testenv and run there. It records:

- the SHA-256, mode, owner and SELinux label of every file under `/boot`, `/etc`, `/usr/bin`, `/usr/sbin`, `/usr/lib/systemd`
  and every root named in any `touches.files` glob
- `systemctl list-unit-files` and `list-units` state
- the runtime vocabulary: `chronyc -n sources`, `nft list ruleset`, `ip rule`/`ip route show table all`,
  `/proc/mounts`, `getenforce`, `getsebool -a`, `lsmod`, and the sysctl keys any break declares

Paths that change in normal operation (journal, chrony drift file, dnf cache, Ansible's temporary files)
are listed in `go/e2e/fingerprint_ignore.yml`. Changes outside the scanned roots aren't seen. That's a known limit,
not a guarantee.

### Running

```bash
cd go
go test -tags e2e -timeout 0 -v ./e2e/...                         # everything
go test -tags e2e -timeout 0 -v -run 'TestBreaks/cheap/file_swap' ./e2e/...   # one break
go test -tags e2e -timeout 0 -v ./e2e/... -args -rebuild          # force a fresh build and snapshots
```
