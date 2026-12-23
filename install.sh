#!/bin/sh
# Installs or updates tack: https://github.com/gettack/tack
#
#   curl -fsSL https://tack.naosis.me/install.sh | sh
#   curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
#
# This script:
#   - downloads the release archive from GitHub Releases, with SHA256SUMS and
#     its minisign signature, into a temporary directory;
#   - checks the SHA-256 sum, and the signature if minisign is installed;
#   - installs /usr/local/bin/tack (root:root 0755);
#   - creates the tack system group, /etc/tack (root:tack 0750) and
#     /var/lib/tack (root:tack 2770);
#   - offers to add your account to the tack group.
# It never installs Docker, never touches the docker group, SSH, the firewall
# or services, and writes nowhere else.
#
# Run the script again to update tack.
set -eu

REPO="gettack/tack"
BIN="/usr/local/bin/tack"
# minisign public key of the releases (see RELEASING.md).
MINISIGN_PUBKEY="RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U"

say() { printf '%s\n' "$*"; }
warn() { printf '⚠ %s\n' "$*" >&2; }
die() {
	printf '✗ %s\n' "$*" >&2
	exit 1
}

parse_args() {
	VERSION=""
	while [ $# -gt 0 ]; do
		case "$1" in
		--version)
			[ $# -ge 2 ] || die "--version needs a number, for example --version 0.1.0"
			VERSION="${2#v}"
			shift 2
			;;
		-h | --help)
			say "Usage: install.sh [--version X.Y.Z]"
			exit 0
			;;
		*) die "unknown option: $1 (only --version is accepted)" ;;
		esac
	done
}

detect_platform() {
	[ "$(uname -s)" = "Linux" ] || die "tack only runs on Linux (this system: $(uname -s))"
	case "$(uname -m)" in
	x86_64 | amd64) ARCH="amd64" ;;
	aarch64 | arm64) ARCH="arm64" ;;
	*) die "unsupported architecture $(uname -m) (amd64 or arm64 required)" ;;
	esac
}

detect_privileges() {
	if [ "$(id -u)" -eq 0 ]; then
		SUDO=""
	elif command -v sudo >/dev/null 2>&1; then
		SUDO="sudo"
	else
		die "you must be root or have sudo. Manual installation: see https://github.com/$REPO#manual-installation"
	fi
}

check_dependencies() {
	# After "su root" on Debian, PATH stays the one of the user, without the
	# directory of groupadd and usermod.
	PATH="$PATH:/usr/sbin:/sbin"
	for cmd in curl tar sha256sum git install; do
		command -v "$cmd" >/dev/null 2>&1 || die "required command not found: $cmd"
	done
	command -v groupadd >/dev/null 2>&1 || die "groupadd not found: create the tack system group by hand"
	if ! command -v docker >/dev/null 2>&1; then
		warn "docker is missing: the compose/* shortcuts will not work. tack does not install it."
	fi
}

download() {
	archive="tack_linux_${ARCH}.tar.gz"
	if [ -n "$VERSION" ]; then
		base="https://github.com/$REPO/releases/download/v$VERSION"
	else
		base="https://github.com/$REPO/releases/latest/download"
	fi
	say "Downloading $archive (${VERSION:-latest version})"
	for file in "$archive" SHA256SUMS SHA256SUMS.minisig; do
		curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/$file" "$base/$file" ||
			die "cannot download $base/$file"
	done
}

verify() {
	line=$(grep "  $archive\$" "$TMP/SHA256SUMS") || die "$archive is not in SHA256SUMS"
	(cd "$TMP" && printf '%s\n' "$line" | sha256sum -c - >/dev/null) ||
		die "wrong SHA-256 checksum for $archive: installation cancelled"
	say "✓ SHA-256 checksum verified"
	if command -v minisign >/dev/null 2>&1; then
		minisign -Vq -P "$MINISIGN_PUBKEY" -m "$TMP/SHA256SUMS" -x "$TMP/SHA256SUMS.minisig" ||
			die "invalid signature for SHA256SUMS: installation cancelled"
		say "✓ minisign signature verified"
	else
		warn "minisign is missing: the signature of SHA256SUMS is not checked (apt install minisign)"
	fi
}

install_files() {
	tar -xzf "$TMP/$archive" -C "$TMP" tack
	$SUDO install -m 0755 -o root -g root "$TMP/tack" "$BIN"
	if ! getent group tack >/dev/null 2>&1; then
		$SUDO groupadd --system tack
		say "✓ tack system group created"
	fi
	$SUDO install -d -m 0750 -o root -g tack /etc/tack
	$SUDO install -d -m 2770 -o root -g tack /var/lib/tack
	say "✓ $($BIN version) installed in $BIN"
}

offer_group() {
	user="${SUDO_USER:-$(id -un)}"
	[ "$user" != "root" ] || return 0
	if id -nG "$user" | tr ' ' '\n' | grep -qx tack; then
		return 0
	fi
	command="sudo usermod -aG tack $user"
	# /dev/tty exists even without a terminal (CI, SSH): only opening it tells.
	if (: </dev/tty >/dev/tty) 2>/dev/null; then
		printf 'Add %s to the tack group (needed to deploy without root)? [y/N] ' "$user" >/dev/tty
		read -r answer </dev/tty || answer=""
		case "$answer" in
		y | Y | yes)
			$SUDO usermod -aG tack "$user"
			say "✓ $user added to the tack group: log in again for it to take effect"
			return 0
			;;
		esac
	fi
	say "To deploy with the $user account: $command (then log in again)"
}

summary() {
	say ""
	say "Next steps:"
	say "  1. project secrets: sudo install -m 0640 -o root -g tack /dev/null /etc/tack/<project>.env"
	say "  2. in the project repository: tack init, then tack validate and tack plan"
	say "  3. deploy: tack deploy"
	say "Uninstall: sudo tack uninstall (--purge also deletes /etc/tack and /var/lib/tack)"
}

main() {
	parse_args "$@"
	[ -n "$MINISIGN_PUBKEY" ] ||
		die "this script has no public key: use the one published at https://tack.naosis.me/install.sh"
	detect_platform
	detect_privileges
	check_dependencies
	TMP=$(mktemp -d)
	trap 'rm -rf "$TMP"' EXIT
	trap 'exit 1' INT TERM
	download
	verify
	install_files
	offer_group
	summary
}

# Everything is in main, called on the last line: a truncated download runs
# nothing.
main "$@"
