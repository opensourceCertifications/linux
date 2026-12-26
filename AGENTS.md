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
- Don't break the lab's own plumbing: root SSH from monitor, the TCP report channel back to the monitor,
  and the denylist in `go/library/file_selector.go`.
- **The grading path is not plumbing.** Breaks may (and are meant to) damage what Ansible and the checks need
  on testenv: Python, rpm/dnf, networking, the clock. Repairing it is the candidate's job; if testenv can't be
  graded, the candidate fails. This is deliberate. Don't "fix" it by extending the denylist, and don't flag it
  as an exam bug. Why: `docs/philosophy.md`.
- Nothing escapes the VM pair: no spreading to other hosts, no sending data outside the lab network, and no
  targeting addresses other than the lab VMs.

Architecture, the break contract, commands and conventions are in `CLAUDE.md` and `docs/overview.md`.
