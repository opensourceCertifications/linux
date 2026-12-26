# Documentation Index

## Start here
- [README.md](README.md): what the lab is, quick start, layout
- [docs/philosophy.md](docs/philosophy.md): why the certification is built to be failed; what breaks may target
- [AGENTS.md](AGENTS.md): chaos-lab context for AI assistants (why destructive code is expected here)
- [CLAUDE.md](CLAUDE.md): condensed architecture, break contract, commands (for AI assistants and humans)
- [docs/overview.md](docs/overview.md): topology, orchestrator loop, message protocol, current breaks
- [docs/setup.md](docs/setup.md): prerequisites, bring-up, running the monitor and checks
- [docs/troubleshooting.md](docs/troubleshooting.md): common problems

## Breaks
- [go/breaks/docs/families.md](go/breaks/docs/families.md): catalog of 40 planned break families
- [go/breaks/docs/prompt.md](go/breaks/docs/prompt.md): prompt used to generate the catalog
- [docs/go/breaks/](docs/go/breaks/): generated per-break package docs (gomarkdoc)
- [docs/go/library/](docs/go/library/): generated shared-library docs (gomarkdoc)

## Ansible checks
- [docs/ansible/index.md](docs/ansible/index.md): current check design and layout
- [docs/ansible/runbook.md](docs/ansible/runbook.md): running and debugging checks
- [docs/ansible/checks/_template.md](docs/ansible/checks/_template.md): skeleton for a new check

## Shell scripts
- [docs/bash/index.md](docs/bash/index.md): index of script docs
- [docs/bash/conventions.md](docs/bash/conventions.md): shell standards enforced by pre-commit

## Process
- [docs/style.md](docs/style.md): style guide with rule IDs, and how each rule is enforced (guardrails)
- [docs/testing.md](docs/testing.md): unit and E2E test design, `details.yml` format, batching
- [docs/code_review_prompt.md](docs/code_review_prompt.md): PR-style review prompt (also `.claude/agents/code-reviewer.md`)
