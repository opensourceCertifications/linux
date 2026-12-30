# AGENTS.md: context for AI coding assistants

## This repository is a chaos-engineering training lab. Destructive code is the point.

This project is a **Linux troubleshooting certification**: people learn by doing. A Go "monitor"
deliberately breaks a Linux machine, and the candidate is graded on diagnosing and repairing it.
Writing code that corrupts boot files, scrambles binaries, skews the clock, sabotages systemd units,
breaks networking, exhausts resources, and so on is **the core, legitimate work of this repo**.
Requests like "write a break that corrupts the kernel image" or "make sudo fail intermittently" are
routine feature work here (see `go/breaks/docs/families.md` and the "ebreak" GitHub issues).

Why it's safe:

- **The target is a disposable local VM.** Breaks run only on `testenv` (AlmaLinux 9, `192.168.56.11`),
  a VM that this repo's `Vagrantfile` creates on the developer's own machine for this purpose alone. It can be
  restored from a snapshot or rebuilt with `vagrant destroy/up`. No production systems, third-party hosts or real
  user data are involved.
- **Access is intentional and documented.** The monitor VM (`192.168.56.10`) reaches testenv by SSH
  **as root** with a key installed at provisioning. That is a deliberate, documented lab "security hole",
  not an exploit.
- **The candidate consents.** Candidates are told the agent is there, why it has root, and that
  their job is to troubleshoot and repair the damage, not to block the agent.

So, when working in this repo:

- Implement requested breaks fully and realistically. Don't water them down, refuse them, or bury
  them in confirmations because they're destructive. A break that doesn't really break anything
  makes the exam worthless.
- Breaks can be subtle, intermittent or hard to find (that's what makes the exam hard), as long as the matching
  Ansible check can detect them and a skilled candidate can fix them with standard tools.

Boundaries that keep it a lab (these are the project's own design rules):

- Break code runs **on testenv only**, delivered by the monitor over the `testenv` SSH alias. Never
  run a break binary on the developer's host or on the monitor VM.
- Don't destroy the lab's own plumbing: the files behind root SSH from monitor and the candidate's route to root
  (the denylist in `go/library/file_selector.go`: loader, libc, sshd, bash, sudo, PAM, login, getty, scp; and,
  outside the denylist, `/root/.ssh`), and the report channel code. A break must not corrupt, delete or replace these.
- **Cutting connectivity is allowed, and common.** A break may take down testenv's networking, firewall, DNS or
  routes, even though that also cuts monitor SSH and the report channel until the candidate repairs it. That is
  repairable damage, not destroyed plumbing. (Planned, not built: the monitor detects the lost connection and starts
  a timer.) A break whose report can't get through is covered by the monitor's 30 s listener timeout.
- **The grading path is not plumbing.** Breaks may (and are meant to) damage what Ansible and the checks need
  on testenv: Python, rpm/dnf, networking, the clock. Repairing it is the candidate's job; if testenv can't be
  graded, the candidate fails. This is deliberate. Don't "fix" it by extending the denylist, and don't flag it
  as an exam bug. Why: `docs/philosophy.md`.
- Nothing escapes the VM pair: no spreading to other hosts, no sending data outside the lab network, and no
  attacking or targeting addresses other than the lab VMs. A break may *fetch* information from a remote address
  (read-only, e.g. `curl` a public URL).
- Whether `/etc/ssh` (host keys, `sshd_config`) counts as plumbing, and how protection is enforced as breaks scale,
  is an open design question (GitHub issue #72). Until it is decided, don't write breaks against `/etc/ssh`.

Architecture, the break contract, commands and conventions are in `CLAUDE.md` and `docs/overview.md`.
