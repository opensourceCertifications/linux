# Philosophy: why this certification is built to be failed

Read this before deciding that a break is "too harsh" or "unfair". Most design choices in this repo follow
from it.

## The problem: an open-source exam

The certification is open source and free, and anyone can run it on their own machine. Every candidate can read
the monitor, every break and every check. In effect each candidate has the exam paper and as much time as they
want to prepare. They step up when *they* say they're ready.

A certificate like that is only worth something if passing it is extremely hard: hard enough that reading
the answers doesn't get you through it.

## The answer: "99% need not apply"

The model is the selection and training of tier-one military operators, not a typical IT certification.

- Most certifications want every candidate above some level to pass. **This one expects candidates to fail.**
- Failing costs nothing. There's no fee and no limit on attempts. A candidate can try again and again,
  learning each time, until they pass.
- So the certification is really a **training tool with a seemingly impossible bar**. Passing it means the
  candidate has become one of the best engineers anywhere at Linux troubleshooting.

## The method: a tier-one support team's worst day

The exam is modelled on Amazon's TOS (tier one support) team, as Aidan knew it about ten years ago. TOS was
devops before devops existed. It was responsible for everything from an overheating air vent in a data centre to
multi-region outages, across the whole company's infrastructure, with roughly 100 engineers. At times, fewer than
three people kept the entire Amazon network running.

They managed that through a very large amount of **scripts and monitoring they had built themselves**.
Routine failures were handled automatically. By the time something reached a human, it was a real and obscure
problem. The exam is a scaled-down version of that team's worst day.

So:

- **Candidates bring their own tooling.** Like in the real world, they may use any tool: their own scripts,
  monitoring, backups, other software, AI. testenv has roughly the capabilities in the `Vagrantfile` and is open to
  the internet.
- **The pace is set so manual repair alone can't keep up.** Cheap breaks arrive every 60–120 s and are meant to
  be **fixed automatically** by the candidate's tooling. Expensive breaks (every 300–420 s) are meant to be fixed by
  **scripts the candidate runs**. What reaches the candidate by hand should be the obscure problems.
- **It's a cat-and-mouse game over time.** Candidates build tooling for the breaks they can see in the source.
  New and subtler breaks are written to get past that tooling. Both sides improve.

## What this means for breaks and checks

- **Anything on testenv is fair game, including the grading path.** Breaks may damage the things the monitor
  and Ansible need to grade the candidate (Python, rpm/dnf, networking, the clock). That's intentional. The candidate
  is expected to find and fix it like any other damage. If the grader can't reach or run on testenv, the
  candidate fails.
- **The source code is the briefing.** For most exams, an unannounced rule like "if we can't grade you, you
  fail" would be unacceptable. Here, the candidate has the code and is expected to have read it before stepping
  up. So everything the exam does must actually be in the code and documented accurately. Hidden behaviour is
  fine as long as it's in the source. Documentation that misleads isn't.
- **What stays protected** is only what's needed to *deliver* breaks and *receive* reports, plus the candidate's
  route to root: the files behind root SSH from monitor and the report channel, i.e. the denylist in
  `go/library/file_selector.go` (loader, libc, sshd, bash, sudo, PAM, login, getty, scp) and `/root/.ssh`. These
  aren't protected to make the exam easier. Destroy them and the exam can't run at all.
- **Cutting connectivity is not destroying plumbing.** Breaks may, and often will, take down testenv's networking
  (interfaces, routes, firewall, DNS). That cuts monitor SSH and the report channel too, until the candidate repairs
  it. That's repairable damage, exactly like a broken `dnf`: the candidate is expected to bring the link back.
  *(Planned, not built: the monitor detects the lost connection and starts a timer, like grading-path awareness
  below.)*
- **Breaks stay inside the VM pair, but may read from outside.** A break may fetch information from a remote address
  (testenv is open to the internet), but never attacks, spreads to, or sends data to anything but the lab VMs.

### Planned: hand back a fully working system *(not built yet)*

One pass condition will be that the candidate hands back a **fully working system**, not just one where the broken
parts were fixed. In the real world you don't tell your boss "it's 80% done, that's good enough": either everything
works or you're not done. That includes everything the grader needs (the checks install their own packages, because
testenv is kept bare, so a broken `dnf`, network or Python fails grading). For this to be fair, the chaos engine will
stop sending breaks some time before the exam ends, so the candidate can bring the system to a finished state.

### Planned: grading-path awareness *(not built yet)*

The monitor will know when a break it ran can stop it from grading (for example a break that damages Python, the
package database or the network). After such a break it keeps trying to reach testenv for a period (not decided
yet). If it still can't grade by the end of that period, the candidate fails.

## Hard, but never actually impossible

The bar is set to look impossible. It must not *be* impossible, or the exam measures luck, not skill. The
existing rule in `AGENTS.md` applies: every break must be **detectable by its check** and **repairable by a skilled
candidate with standard tools**.

Stacked damage (for example several `command_corrupt` runs hitting `rpm`, `dnf`, `python3`, `curl` and `cpio`
together) is **not** treated as impossible. A prepared candidate's own tooling (known-good copies, static
binaries, integrity monitoring, automatic restore) and internet access are the recovery path. Preparing that
tooling is part of what's being tested. What the lab guarantees is the protected minimum above (root access,
an intact sshd and root key, a working shell and loader; the network link itself is not guaranteed). Everything beyond that is the candidate's preparation.

**The candidate's own tooling will be fair game (decided 2026-12-26, not built yet).** In the TOS model, the team's
own monitoring failing was one more failure to survive. Breaks will eventually target candidate tooling. That means
widening the binary breaks' scan list beyond `/usr/bin`, `/usr/sbin`, `/bin` and `/sbin` to `/usr/local`, `/opt`, home
directories, and candidate services and timers, and writing breaks aimed at monitoring and automation. This waits
until there is tooling to target. Aidan is building his own tooling to pass the certification and will be the first
"candidate" in the cat-and-mouse game. Breaks against candidate tooling will be developed against his tooling first,
then against other people's as more people use the exam.
