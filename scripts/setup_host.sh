#!/usr/bin/env bash
## setup_host.sh: prepare a Linux host to run the chaos lab (Vagrant + libvirt/KVM + virtiofs).
## Usage: bash scripts/setup_host.sh [--dev] [--dry-run] [--help]
##   --dev      also install development tooling (linters, pre-commit, Prettier, gomarkdoc)
##   --dry-run  print the commands that would change the system, without running them
## Run as your normal user (not root): privileged steps use sudo, and the Vagrant plugin
## is installed for your user. Safe to re-run: steps that are already done are skipped.
## Automatic package + Vagrant installation is implemented for: Debian/Ubuntu (tested on Ubuntu 24.04).
## Other distros: those steps print what to install by hand; every other step still runs.
## It never stops at the first problem: anything it cannot fix itself (e.g. virtualization disabled
## in BIOS/UEFI) is listed as a BLOCKER at the end with instructions, and the script exits 1.
## To add a distro: write install_packages_<family>, install_vagrant_<family>, dev_packages_<family>
## and extend detect_family.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEV=0
DRY_RUN=0
NEEDS_RELOGIN=0
WARNINGS=()
BLOCKERS=()
# Overridable for testing only.
KVM_DEVICE="${KVM_DEVICE:-/dev/kvm}"
CPUINFO="${CPUINFO:-/proc/cpuinfo}"

# ---------------------------------------------------------------------------
# helpers
# ---------------------------------------------------------------------------
log() { printf '\n==> %s\n' "$*"; }
info() { printf '    %s\n' "$*"; }
warn() {
	printf '    WARNING: %s\n' "$*" >&2
	WARNINGS+=("$*")
}
# blocker: something this script cannot fix; reported at the end, makes the script exit 1
blocker() {
	printf '    BLOCKER: %s\n' "$*" >&2
	BLOCKERS+=("$*")
}
die() {
	printf '\nERROR: %s\n' "$*" >&2
	exit 1
}

# run: execute a command that changes the system (or just print it in --dry-run)
run() {
	if ((DRY_RUN)); then
		printf '    [dry-run] %s\n' "$*"
	else
		"$@"
	fi
}
run_root() { run sudo "$@"; }

have() { command -v "$1" > /dev/null 2>&1; }

# output_matches PATTERN CMD...: true if CMD's stdout matches the extended regex PATTERN.
# Captures the output first (no grep -q in a pipe, which races with pipefail).
output_matches() {
	local pattern="$1" out
	shift
	out="$("$@" 2> /dev/null || true)"
	grep -Eq -- "$pattern" <<< "$out"
}

usage() {
	sed -n 's/^## \{0,1\}//p' "${BASH_SOURCE[0]}"
	exit 0
}

# ---------------------------------------------------------------------------
# platform detection
# ---------------------------------------------------------------------------
OS_ID=""
OS_LIKE=""
OS_PRETTY=""
OS_CODENAME=""
FAMILY="unknown"

detect_family() {
	if [[ -r /etc/os-release ]]; then
		# shellcheck disable=SC1091
		. /etc/os-release
		OS_ID="${ID:-}"
		OS_LIKE="${ID_LIKE:-}"
		OS_PRETTY="${PRETTY_NAME:-$OS_ID}"
		OS_CODENAME="${UBUNTU_CODENAME:-${VERSION_CODENAME:-}}"
	fi
	case " $OS_ID $OS_LIKE " in
	*" debian "* | *" ubuntu "*) FAMILY="debian" ;;
	*" fedora "* | *" rhel "* | *" centos "*) FAMILY="fedora" ;;
	*" arch "*) FAMILY="arch" ;;
	*" suse "* | *" opensuse "*) FAMILY="suse" ;;
	*) FAMILY="unknown" ;;
	esac
}

# Distro-neutral description of what the lab needs; printed when no installer exists yet.
print_manual_requirements() {
	info "Install these with your package manager, then re-run this script:"
	info "  - QEMU/KVM and the libvirt daemon + client tools (virsh)"
	info "  - libvirt development headers, pkg-config, a C toolchain (gcc, make)"
	info "  - Ruby development headers, libxml2/libxslt/zlib development headers"
	info "  - virtiofsd (shared folders), dnsmasq and ebtables (libvirt networking)"
}

# ---------------------------------------------------------------------------
# package installers (one pair per family)
# ---------------------------------------------------------------------------
DEBIAN_PACKAGES=(
	qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients virtiofsd ebtables dnsmasq-base
	# build dependencies for the vagrant-libvirt plugin
	libvirt-dev libxml2-dev libxslt1-dev zlib1g-dev ruby-dev build-essential pkg-config
)
# Dev tools as "package:command". A package is skipped when its command already exists, however it was
# installed (nvm, NodeSource, a tarball, …). Distro npm clashes with NodeSource/nvm Node, so never force it.
DEBIAN_DEV_TOOLS=(golang-go:go shellcheck:shellcheck shfmt:shfmt nodejs:node npm:npm pipx:pipx rubocop:rubocop git:git)

apt_install_missing() {
	local missing=() pkg
	for pkg in "$@"; do
		# shellcheck disable=SC2016 # ${Status} is a dpkg-query format field, not a shell variable
		if ! output_matches 'install ok installed' dpkg-query -W -f='${Status}' "$pkg"; then
			missing+=("$pkg")
		fi
	done
	if ((${#missing[@]} == 0)); then
		info "all packages already installed"
		return
	fi
	info "installing: ${missing[*]}"
	run_root apt-get update
	run_root env DEBIAN_FRONTEND=noninteractive apt-get install -y "${missing[@]}"
}

install_packages_debian() { apt_install_missing "${DEBIAN_PACKAGES[@]}"; }

# Official HashiCorp apt repository (https://developer.hashicorp.com/vagrant/install).
install_vagrant_debian() {
	local keyring=/usr/share/keyrings/hashicorp-archive-keyring.gpg
	local list=/etc/apt/sources.list.d/hashicorp.list
	if [[ -z "$OS_CODENAME" ]]; then
		blocker "could not determine the release codename from /etc/os-release; install Vagrant from" \
			"https://developer.hashicorp.com/vagrant/install, then re-run this script."
		return
	fi
	apt_install_missing curl gpg ca-certificates
	if [[ ! -s "$keyring" ]]; then
		run_root bash -c "curl -fsSL https://apt.releases.hashicorp.com/gpg | gpg --dearmor -o '$keyring'"
	fi
	if [[ ! -s "$list" ]]; then
		local arch
		arch="$(dpkg --print-architecture)"
		run_root bash -c "printf '%s\\n' 'deb [arch=$arch signed-by=$keyring] https://apt.releases.hashicorp.com $OS_CODENAME main' > '$list'"
	fi
	run_root apt-get update
	run_root env DEBIAN_FRONTEND=noninteractive apt-get install -y vagrant
}
dev_packages_debian() {
	local entry wanted=()
	for entry in "${DEBIAN_DEV_TOOLS[@]}"; do
		if have "${entry#*:}"; then
			info "${entry#*:} already available ($(command -v "${entry#*:}"))"
		else
			wanted+=("${entry%%:*}")
		fi
	done
	((${#wanted[@]} == 0)) || apt_install_missing "${wanted[@]}"
}

install_packages() {
	log "Installing host packages ($OS_PRETTY, family: $FAMILY)"
	if declare -F "install_packages_$FAMILY" > /dev/null; then
		"install_packages_$FAMILY"
	else
		warn "no package installer for '$FAMILY' yet; skipping package installation"
		print_manual_requirements
	fi
}

# ---------------------------------------------------------------------------
# distro-neutral steps
# ---------------------------------------------------------------------------
check_prereqs() {
	log "Checking prerequisites"
	((EUID != 0)) || die "run this as your normal user, not root (it uses sudo where needed)"
	[[ "$(uname -m)" == "x86_64" ]] || warn "CPU is $(uname -m); the almalinux/9 box used by the lab is x86_64"
	if ((!DRY_RUN)); then
		sudo -v || die "sudo is required for package and service setup"
	fi
}

# ensure_kvm: make /dev/kvm available, or explain exactly why it can't be from here.
ensure_kvm() {
	log "Checking hardware virtualization (KVM)"
	if [[ -e "$KVM_DEVICE" ]]; then
		info "$KVM_DEVICE present"
		return
	fi

	# 1) CPU supports it but the kvm module isn't loaded: fixable here.
	local module=""
	if output_matches '(^| )vmx( |$)' cat "$CPUINFO"; then
		module=kvm_intel
	elif output_matches '(^| )svm( |$)' cat "$CPUINFO"; then
		module=kvm_amd
	fi
	if [[ -n "$module" ]]; then
		info "CPU supports virtualization; loading $module"
		run_root modprobe "$module" || true
		if ((DRY_RUN)) || [[ -e "$KVM_DEVICE" ]]; then
			info "$KVM_DEVICE available"
			return
		fi
	fi

	# 2) We're inside a VM without nested virtualization, or 3) it's disabled in firmware.
	local virt
	virt="$(systemd-detect-virt 2> /dev/null)" || true
	if [[ -n "$virt" && "$virt" != "none" ]]; then
		blocker "this machine is itself a virtual machine ($virt) without nested virtualization." \
			"Enable nested virtualization for this VM on its host hypervisor, then re-run this script."
	else
		blocker "hardware virtualization is disabled in the BIOS/UEFI. An operating system cannot switch it on:" \
			"reboot into firmware setup, enable Intel VT-x / AMD-V (also called 'Virtualization Technology'" \
			"or 'SVM Mode'), save, boot, then re-run this script."
	fi
}

# ensure_vagrant: install Vagrant if missing, using the distro's installer when one exists.
ensure_vagrant() {
	log "Checking Vagrant"
	if have vagrant; then
		info "$(vagrant --version)"
		return
	fi
	if declare -F "install_vagrant_$FAMILY" > /dev/null; then
		"install_vagrant_$FAMILY"
	else
		blocker "no automatic Vagrant install for '$FAMILY' yet: install it from" \
			"https://developer.hashicorp.com/vagrant/install, then re-run this script."
	fi
}

configure_libvirt() {
	log "Configuring libvirt"
	if have systemctl; then
		if systemctl is-active --quiet libvirtd 2> /dev/null; then
			info "libvirtd already running"
		else
			run_root systemctl enable --now libvirtd
		fi
	else
		warn "systemctl not found; make sure the libvirt daemon is running"
	fi

	local user="${USER:-$(id -un)}" group
	for group in libvirt kvm; do
		if ! getent group "$group" > /dev/null; then
			if ((DRY_RUN)); then
				# the group is normally created by the libvirt/qemu packages installed above
				info "[dry-run] sudo usermod -aG $group $user   (group created by the package install)"
				NEEDS_RELOGIN=1
			else
				warn "group '$group' does not exist on this system; skipping"
			fi
		elif output_matches "(^| )$group( |$)" id -nG "$user"; then
			info "$user already in group $group"
		else
			run_root usermod -aG "$group" "$user"
			NEEDS_RELOGIN=1
		fi
	done
}

ensure_default_network() {
	log "Ensuring libvirt 'default' network"
	if ! have virsh; then
		if ((DRY_RUN)); then
			info "virsh not installed yet; would define/start the default network after install"
			return
		fi
		warn "virsh not found; skipping network setup"
		return
	fi
	local virsh=(sudo virsh -c qemu:///system)
	if ! "${virsh[@]}" net-info default > /dev/null 2>&1; then
		local xml=/usr/share/libvirt/networks/default.xml
		[[ -r "$xml" ]] || {
			warn "no default network and $xml missing; define one manually"
			return
		}
		run "${virsh[@]}" net-define "$xml"
	fi
	if output_matches '^Autostart:\s+yes' "${virsh[@]}" net-info default; then
		info "default network autostart already enabled"
	else
		run "${virsh[@]}" net-autostart default
	fi
	if output_matches '^Active:\s+yes' "${virsh[@]}" net-info default; then
		info "default network already active"
	else
		run "${virsh[@]}" net-start default
	fi
}

install_vagrant_plugin() {
	log "Installing vagrant-libvirt plugin"
	if ! have vagrant && ((!DRY_RUN)); then
		info "skipped: Vagrant is not installed (see blockers)"
		return
	fi
	if output_matches '^vagrant-libvirt ' vagrant plugin list; then
		info "$(vagrant plugin list | grep '^vagrant-libvirt ')"
		return
	fi
	if ! run vagrant plugin install vagrant-libvirt; then
		die "vagrant plugin install vagrant-libvirt failed; copy the output above into a bug report/issue"
	fi
}

install_dev_tools() {
	log "Installing development tooling (--dev)"
	if declare -F "dev_packages_$FAMILY" > /dev/null; then
		# dev tooling is optional: a failure here must not stop the remaining tool installs
		"dev_packages_$FAMILY" || warn "some dev packages failed to install; see the apt output above"
	else
		warn "no dev package list for '$FAMILY'; install Go, shellcheck, shfmt, node/npm, pipx and rubocop manually"
	fi
	if have pipx; then
		local tool
		for tool in pre-commit ansible-lint; do
			if output_matches "^$tool " pipx list --short; then
				info "$tool already installed (pipx)"
			else
				run pipx install "$tool"
			fi
		done
	fi
	if have go || ((DRY_RUN)); then
		have golangci-lint || run env GOBIN="$HOME/.local/bin" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
		have gomarkdoc || run env GOBIN="$HOME/.local/bin" go install github.com/princjef/gomarkdoc/cmd/gomarkdoc@latest
	fi
	if have npm || ((DRY_RUN)); then
		run npm --prefix "$REPO_ROOT" install
	fi
	info "Go tools install into ~/.local/bin; make sure it is on your PATH"
}

validate_vagrantfile() {
	log "Validating Vagrantfile with the libvirt provider"
	if ((DRY_RUN)); then
		info "[dry-run] (cd $REPO_ROOT && VAGRANT_DEFAULT_PROVIDER=libvirt vagrant validate)"
		return
	fi
	if ! have vagrant; then
		info "skipped: Vagrant is not installed (see blockers)"
		return
	fi
	local cmd="cd '$REPO_ROOT' && VAGRANT_DEFAULT_PROVIDER=libvirt vagrant validate"
	# A group added by this run isn't active in the current login yet; sg runs the
	# check with it, so libvirt doesn't refuse the connection.
	if getent group libvirt > /dev/null && ! output_matches '(^| )libvirt( |$)' id -nG; then
		info "libvirt group not active in this login yet; validating via 'sg libvirt'"
		sg libvirt -c "$cmd" || warn "vagrant validate failed; see output above"
	else
		bash -c "$cmd" || warn "vagrant validate failed; see output above"
	fi
}

summary() {
	log "Done"
	if ((${#WARNINGS[@]})); then
		info "Warnings:"
		local w
		for w in "${WARNINGS[@]}"; do info "  - $w"; done
	fi
	if ((NEEDS_RELOGIN)); then
		info "You were added to new groups: log out and back in (or reboot) before 'vagrant up'."
	fi
	if ((${#BLOCKERS[@]})); then
		info ""
		info "Setup is NOT complete. Fix these, then re-run this script (finished steps are skipped):"
		local b
		for b in "${BLOCKERS[@]}"; do info "  - $b"; done
		exit 1
	fi
	info "Next: cd $REPO_ROOT && vagrant up   (first run downloads the box and updates both VMs)"
}

# ---------------------------------------------------------------------------
# main
# ---------------------------------------------------------------------------
main() {
	local arg
	for arg in "$@"; do
		case "$arg" in
		--dev) DEV=1 ;;
		--dry-run) DRY_RUN=1 ;;
		-h | --help) usage ;;
		*) die "unknown argument: $arg (see --help)" ;;
		esac
	done

	detect_family
	check_prereqs
	ensure_kvm
	install_packages
	ensure_vagrant
	configure_libvirt
	ensure_default_network
	install_vagrant_plugin
	if ((DEV)); then install_dev_tools; fi
	validate_vagrantfile
	summary
}

# Run only when executed, not when sourced (lets tests call individual functions).
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
	main "$@"
fi
