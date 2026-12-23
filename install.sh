#!/bin/sh
# Installe ou met à jour tack : https://github.com/gettack/tack
#
#   curl -fsSL https://tack.naosis.me/install.sh | sh
#   curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
#
# Ce script :
#   - télécharge l'archive de la version depuis GitHub Releases, avec
#     SHA256SUMS et sa signature minisign, dans un dossier temporaire ;
#   - vérifie la somme SHA-256, et la signature si minisign est installé ;
#   - installe /usr/local/bin/tack (root:root 0755) ;
#   - crée le groupe système tack, /etc/tack (root:tack 0750) et
#     /var/lib/tack (root:tack 2770) ;
#   - propose d'ajouter votre compte au groupe tack.
# Il n'installe jamais Docker, ne touche ni au groupe docker, ni à SSH, ni au
# pare-feu, ni aux services, et n'écrit nulle part ailleurs.
#
# Relancer le script met tack à jour.
set -eu

REPO="gettack/tack"
BIN="/usr/local/bin/tack"
# Clé publique minisign des versions publiées (voir RELEASING.md).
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
			[ $# -ge 2 ] || die "--version attend un numéro, par exemple --version 0.1.0"
			VERSION="${2#v}"
			shift 2
			;;
		-h | --help)
			say "Utilisation : install.sh [--version X.Y.Z]"
			exit 0
			;;
		*) die "option inconnue : $1 (seule --version est acceptée)" ;;
		esac
	done
}

detect_platform() {
	[ "$(uname -s)" = "Linux" ] || die "tack fonctionne uniquement sous Linux (système détecté : $(uname -s))"
	case "$(uname -m)" in
	x86_64 | amd64) ARCH="amd64" ;;
	aarch64 | arm64) ARCH="arm64" ;;
	*) die "architecture $(uname -m) non prise en charge (amd64 ou arm64)" ;;
	esac
}

detect_privileges() {
	if [ "$(id -u)" -eq 0 ]; then
		SUDO=""
	elif command -v sudo >/dev/null 2>&1; then
		SUDO="sudo"
	else
		die "il faut être root ou disposer de sudo. Installation manuelle : voir https://github.com/$REPO#installation-manuelle"
	fi
}

check_dependencies() {
	for cmd in curl tar sha256sum git install; do
		command -v "$cmd" >/dev/null 2>&1 || die "commande requise introuvable : $cmd"
	done
	command -v groupadd >/dev/null 2>&1 || die "groupadd introuvable : créez le groupe système tack à la main"
	if ! command -v docker >/dev/null 2>&1; then
		warn "docker est absent : les raccourcis compose/* ne fonctionneront pas. tack ne l'installe pas."
	fi
}

download() {
	archive="tack_linux_${ARCH}.tar.gz"
	if [ -n "$VERSION" ]; then
		base="https://github.com/$REPO/releases/download/v$VERSION"
	else
		base="https://github.com/$REPO/releases/latest/download"
	fi
	say "Téléchargement de $archive (${VERSION:-dernière version})"
	for file in "$archive" SHA256SUMS SHA256SUMS.minisig; do
		curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/$file" "$base/$file" ||
			die "téléchargement de $base/$file impossible"
	done
}

verify() {
	line=$(grep "  $archive\$" "$TMP/SHA256SUMS") || die "$archive absent de SHA256SUMS"
	(cd "$TMP" && printf '%s\n' "$line" | sha256sum -c - >/dev/null) ||
		die "somme SHA-256 de $archive incorrecte : installation annulée"
	say "✓ somme SHA-256 vérifiée"
	if command -v minisign >/dev/null 2>&1; then
		minisign -Vq -P "$MINISIGN_PUBKEY" -m "$TMP/SHA256SUMS" -x "$TMP/SHA256SUMS.minisig" ||
			die "signature de SHA256SUMS invalide : installation annulée"
		say "✓ signature minisign vérifiée"
	else
		warn "minisign absent : la signature de SHA256SUMS n'est pas vérifiée (apt install minisign)"
	fi
}

install_files() {
	tar -xzf "$TMP/$archive" -C "$TMP" tack
	$SUDO install -m 0755 -o root -g root "$TMP/tack" "$BIN"
	if ! getent group tack >/dev/null 2>&1; then
		$SUDO groupadd --system tack
		say "✓ groupe système tack créé"
	fi
	$SUDO install -d -m 0750 -o root -g tack /etc/tack
	$SUDO install -d -m 2770 -o root -g tack /var/lib/tack
	say "✓ $($BIN version) installé dans $BIN"
}

offer_group() {
	user="${SUDO_USER:-$(id -un)}"
	[ "$user" != "root" ] || return 0
	if id -nG "$user" | tr ' ' '\n' | grep -qx tack; then
		return 0
	fi
	command="sudo usermod -aG tack $user"
	# /dev/tty existe même sans terminal (CI, SSH) : seule son ouverture le dit.
	if (: </dev/tty >/dev/tty) 2>/dev/null; then
		printf 'Ajouter %s au groupe tack (nécessaire pour déployer sans root) ? [o/N] ' "$user" >/dev/tty
		read -r answer </dev/tty || answer=""
		case "$answer" in
		o | O | oui | y | yes)
			$SUDO usermod -aG tack "$user"
			say "✓ $user ajouté au groupe tack : reconnectez-vous pour que cela prenne effet"
			return 0
			;;
		esac
	fi
	say "Pour déployer avec le compte $user : $command (puis reconnectez-vous)"
}

summary() {
	say ""
	say "Prochaines étapes :"
	say "  1. secrets du projet : sudo install -m 0640 -o root -g tack /dev/null /etc/tack/<projet>.env"
	say "  2. dans le dépôt du projet : tack init, puis tack validate et tack plan"
	say "  3. déployer : tack deploy"
	say "Désinstaller : sudo tack uninstall (--purge supprime aussi /etc/tack et /var/lib/tack)"
}

main() {
	parse_args "$@"
	[ -n "$MINISIGN_PUBKEY" ] ||
		die "ce script n'embarque pas de clé publique : utilisez celui publié sur https://tack.naosis.me/install.sh"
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

# Tout est dans main, appelée en dernière ligne : un téléchargement tronqué
# n'exécute rien.
main "$@"
