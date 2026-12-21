# Setup & Usage

## Prerequisites (host)

- Linux host with KVM, **libvirt** and the `vagrant-libvirt` plugin
  (the Vagrantfile uses virtiofs shared folders, which needs shared memory backing on libvirt)
- Vagrant
- Optional for development: Go 1.24.x, golangci-lint v2, pre-commit, Node (Prettier via `npm install`),
  ansible-lint, shellcheck, shfmt, rubocop, gomarkdoc

### Automated host setup

```bash
bash scripts/setup_host.sh --dry-run   # show what it would change
bash scripts/setup_host.sh             # install libvirt/KVM/virtiofsd, groups, network, vagrant-libvirt
bash scripts/setup_host.sh --dev       # …plus linters, pre-commit, Prettier, gomarkdoc
```

Run it as your normal user; it uses `sudo` where needed and is safe to re-run. Packages
and Vagrant itself are installed automatically on Debian/Ubuntu (tested on Ubuntu 24.04). On other
distros it lists what to install by hand and still does the rest. Anything it can't fix itself, such as
virtualization being disabled in the BIOS/UEFI, is listed as a **BLOCKER** at the end with instructions.
Fix those, then run it again. Log out and back in afterwards if it added you to the
`libvirt`/`kvm` groups.

## Bring up the lab

```bash
vagrant up            # first boot is slow: box download + dnf upgrade on both VMs
vagrant status
```

The monitor's provisioning waits until it can `ssh-keyscan` testenv. Testenv waits for
`transfer/monitor.pub`. Bringing up both VMs together (plain `vagrant up`) avoids a deadlock.

## Access VMs

```bash
vagrant ssh monitor
vagrant ssh testenv
```

## Run the orchestrator (on monitor)

```bash
cd /vagrant/go
go run .                 # or: go build -o /tmp/monitor . && /tmp/monitor
```

To run one particular break once and exit (handy when writing or testing a break):

```bash
go run . -break cheap/file_swap      # names: <cheap|expensive>/<dir>; a bad name lists them all
```

Run it from `/vagrant/go`, because the build step only accepts sources under `./breaks/`.
Ctrl-C stops it cleanly, removing the NTP firewall rules (press it twice to force quit).
It runs until you stop it. Chaos reports are appended to `/tmp/chaos_reports.log`.

## Run the checks (on monitor)

```bash
cd /vagrant/ansible
ansible-playbook checks.yml
cat results/testenv-results.yml
```

`MONITOR_ADDRESS` must be set. It comes from `/etc/environment`, so log in again after provisioning.

## Develop

```bash
npm install                         # local Prettier used by the pre-commit YAML hook
pre-commit install
cd go && go build ./... && go vet ./...
bash scripts/gen_docs.sh            # regenerate docs/go/** after changing Go doc comments
```

## Reset testenv

Breaks are destructive. To start clean, either restore a snapshot or
rebuild it. Snapshots only work while the VM is **shut down**, because libvirt can't snapshot a running VM
with virtiofs shared folders:

```bash
vagrant halt testenv && vagrant snapshot save testenv clean      # once, on a fresh testenv
vagrant halt testenv && vagrant snapshot restore testenv clean && vagrant up testenv   # each reset
# (restore leaves the VM shut off; without `vagrant up` the monitor gets "No route to host")
```

To rebuild it instead: `vagrant destroy -f testenv && vagrant up testenv`. If you rebuild it, refresh the monitor's host key (see
[troubleshooting](troubleshooting.md)).
