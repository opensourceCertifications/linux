# Troubleshooting

## Go modules & linter scope

- The module root is `go/` (module `chaos-agent`). Run `go` and `golangci-lint` from there.
  From the repo root you get _"directory prefix . does not contain modules"_.

## "refusing to build untrusted source path"

- The monitor was started from somewhere other than `go/`. `compileChaosBinary` only builds files
  under `./breaks/`. Run `cd /vagrant/go && go run .`.

## Expensive/cheap cycle never reports, or "No messages received in 30 seconds"

- The break failed to compile. Look for `failed to compile chaos binary` above that line. A common cause
  is a break that uses `MonitorPort`/`Token` without declaring them. Check with
  `cd go && go build -o /dev/null ./breaks/<tier>/<name>/`.
- The break exited without sending `operation_complete`. The monitor waits for its 30 s idle timeout.
- testenv can't reach `MONITOR_ADDRESS:<port>` (a firewall on monitor, or a break that broke networking).

## Decryption failures ("decrypt failed from …")

- Messages are NaCl sealed boxes (`box.SealAnonymous`) encrypted to the per-cycle public key passed
  as `-X main.EncryptionKey`. A break binary left over from an earlier cycle (stale
  `/tmp/break_tool`) encrypts to the wrong key.
- Wire format: `uint32 big-endian length` + base64(ciphertext) + `"\n"`; max 4 MiB.

## SSH from monitor to testenv fails

- `No route to host`: testenv is probably shut off (e.g. after `vagrant snapshot restore`). Run `vagrant up testenv`.

- After recreating testenv, its host key has changed (StrictHostKeyChecking is on). On monitor:
  `ssh-keygen -R 192.168.56.11 && ssh-keyscan -H 192.168.56.11 >> ~/.ssh/known_hosts`
- The key is installed for **root** on testenv. Check `/root/.ssh/authorized_keys` there.

## `vagrant snapshot save` fails: "Migration disabled: vhost-user backend lacks VHOST_USER_PROTOCOL_F_LOG_SHMFD"

- libvirt can't snapshot a **running** VM that has virtiofs shared folders. Run `vagrant halt <vm>` first,
  then `vagrant snapshot save <vm> <name>`, then `vagrant up <vm>`.

## `[fog][WARNING] Unrecognized arguments: libvirt_ip_command`

- Harmless message from vagrant-libvirt 0.12.x. Ignore it.

## NTP redirect left behind / `sudo nft` prompts for a password

- The nft table `ip ntp_nat` is removed when the monitor exits or is stopped with Ctrl-C. Only after a hard kill
  (or a second Ctrl-C) can it be left behind. Clean up with
  `sudo nft delete table ip ntp_nat`.
- The passwordless rule comes from `/etc/sudoers.d/91-vagrant-nft` (written by `scripts/monitor_script.sh`).

## SSH EOF during remote exec

- Closing an SSH session after a `nohup` background start often returns `io.EOF`. Trap and ignore that
  case while still checking real errors.

## Ansible YAML formatting fights

- Keep `---` at the top of YAML docs. Prettier is the formatter, and `.yamllint` is tuned to agree with it.
  If ansible-lint and Prettier disagree, Prettier wins.

## Pre-commit: Node/Prettier hiccups

- The YAML hook uses `./node_modules/.bin/prettier`. Run `npm install` first.

## Rubocop requires Ruby headers

- Install `ruby-dev`/`ruby-devel` on your host if `rubocop` fails building native extensions.
