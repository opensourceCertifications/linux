# Architecture overview

## Topology

| VM        | IP              | Role                                                                     |
|-----------|-----------------|--------------------------------------------------------------------------|
| `monitor` | `192.168.56.10` | Runs the Go orchestrator (`go/main.go`), a fake NTP server, and Ansible. |
| `testenv` | `192.168.56.11` | Candidate's machine. Breaks run here as root.                           |

Both VMs are AlmaLinux 9 (`almalinux/9`), 2 vCPU / 2 GiB, provisioned by Vagrant with the
**libvirt** provider. The repo is mounted at `/vagrant` (virtiofs). `./transfer` is mounted at
`/vagrant_transfer` and is used once at provisioning time to hand the monitor's SSH public key to testenv.

Monitor → testenv access goes through `~vagrant/.ssh/config` on monitor (host alias `testenv`,
`User root`, ed25519 key, strict host-key checking).

Provisioning also exports `MONITOR_ADDRESS`, `TESTENV_ADDRESS` and `ANSIBLE_VARS_PATH` via
`/etc/environment`, installs Go 1.24.5 and Ansible (user-site), and grants
`vagrant ALL=(ALL) NOPASSWD: /usr/sbin/nft` for the NTP redirect.

## Orchestrator loop (`go/main.go`)

On startup the monitor:

1. Starts a **fake NTP server** on UDP `:9123` that serves time skewed by a random −2…+2 s.
   It then installs nftables rules (table `ip ntp_nat`) that redirect testenv's NTP queries to
   `monitor:123` onto `:9123` and SNAT the replies back. The rules are removed on clean exit.
2. Runs one expensive break. *(Branch 69 debug behaviour.)*
3. Loops: run a cheap break, sleep 60–120 s, and every 300–420 s of accumulated sleep run an expensive break.

### One chaos cycle (`runChaosCycle`)

1. `pickRandomFile(<tier dir>)` globs `<tier>/*/*.go`, so each break is a directory holding one `.go` file.
2. `GenerateKeys()` produces a NaCl box keypair (base64).
3. A TCP listener opens on `0.0.0.0:<ephemeral>`.
4. `compileChaosBinary` runs `go build` on the break with
   `-ldflags "-X=main.MonitorIP=… -X=main.MonitorPortStr=… -X=main.EncryptionKey=<public key>"`,
   `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, a cleared `GOFLAGS`, and `GOTOOLCHAIN=local`. It refuses
   any source outside `./breaks/`, so the monitor must be run from `go/`.
5. `scp` the binary to `testenv:/tmp/break_tool` and run it over `ssh`.
6. The accept loop handles messages until every token has completed, or until 30 s pass without a new connection.

## Message protocol

Each message is one TCP connection carrying one frame:

```
uint32 big-endian length | base64( box.SealAnonymous(JSON, monitorPublicKey) ) "\n"
```

Frames over 4 MiB are rejected. The JSON is `ChaosMessage{status, message, token}`
(`go/library/types/shared_types.go`).

| status               | monitor behaviour                                                      |
|----------------------|------------------------------------------------------------------------|
| `init`               | registers `token` as active                                            |
| `chaos_report`, `error` | prints, and appends the JSON to `/tmp/chaos_reports.log` on monitor |
| `general`            | prints                                                                 |
| `variable`           | ignored (placeholder; breaks send e.g. `BrokenFiles,<path>`)          |
| `operation_complete` | removes `token`; when no tokens remain, the listener exits            |

Encryption is one-way: only the monitor holds the private key, and breaks only hold the public key.

## Break contract

Every break in `go/breaks/<tier>/<name>/<name>.go`:

- is `package main` and imports `chaos-agent/library`;
- declares `MonitorIP`, `MonitorPortStr`, `MonitorPort`, `EncryptionKey`, `Token` (the `-X` targets);
- in `init()`: parses the port, creates a token with `library.GenerateToken(16)`, and sends `init`;
- sends `operation_complete` on every exit path, including failures;
- uses `crypto/rand` for all randomness;
- leaves the lab working: SSH as root from monitor, the message channel, and the denylist in
  `go/library/file_selector.go`.

### Current breaks

| Tier      | Break                | Effect                                                                                     | Detected by                 |
|-----------|----------------------|--------------------------------------------------------------------------------------------|-----------------------------|
| cheap     | `broken_boot_loader` | Fully overwrites one of `vmlinuz-*`, `initramfs-*.img`, `grub.cfg`, BLS entries, `grubenv` | `bootloader_check`          |
| cheap     | `command_corrupt`    | Overwrites 15–20 random binaries from `/usr/bin`, `/usr/sbin`, `/bin`, `/sbin`             | `command_integrity_check`   |
| cheap     | `file_swap`          | Cyclically swaps the contents of 15–20 random binaries, preserving their metadata         | `command_integrity_check`   |
| expensive | `time`               | Sets chrony sources offline and adds monitor as the preferred runtime source (skewed time) | `time_sync_check`           |

Planned families: [go/breaks/docs/families.md](../go/breaks/docs/families.md) and GitHub issues #61–#67.

## Checks (Ansible)

`ansible/checks.yml` runs from monitor after a session. Checks find the current state themselves
instead of being told which files were broken. Each one writes
`{<check>: {status: PASS|FAIL, checked: N, …}}` into `/tmp/results.yml` on testenv, and the
results are fetched to `ansible/results/testenv-results.yml`. See [ansible/index.md](ansible/index.md).
