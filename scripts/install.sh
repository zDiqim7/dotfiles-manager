#!/bin/sh
set -eu

REPO="zDiqim7/dotfiles-manager"
BINARY="teto"
INSTALL_DIR="${INSTALL_DIR:-${HOME}/.local/bin}"

err() {
	printf 'error: %s\n' "$1" >&2
	exit 1
}

need_cmd() {
	command -v "$1" >/dev/null 2>&1 || err "required command not found: $1"
}

detect_os() {
	raw_os="$(uname -s 2>/dev/null || printf 'unknown')"
	case "$raw_os" in
		Linux)  printf 'linux' ;;
		Darwin) printf 'darwin' ;;
		MINGW*|MSYS*|CYGWIN*|Windows_NT)
			err "native Windows is not supported; use WSL (Linux) instead"
			;;
		*)
			err "unsupported operating system: ${raw_os}"
			;;
	esac
}

detect_arch() {
	raw_arch="$(uname -m 2>/dev/null || printf 'unknown')"
	case "$raw_arch" in
		x86_64|amd64)  printf 'amd64' ;;
		arm64|aarch64) printf 'arm64' ;;
		*)
			err "unsupported architecture: ${raw_arch}"
			;;
	esac
}

download() {
	url="$1"
	dest="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$dest"
	elif command -v wget >/dev/null 2>&1; then
		wget -qO "$dest" "$url"
	else
		err "either curl or wget is required"
	fi
}

resolve_tag() {
	if [ -n "${TETO_VERSION:-}" ]; then
		case "$TETO_VERSION" in
			v*) printf '%s' "$TETO_VERSION" ;;
			*)  printf 'v%s' "$TETO_VERSION" ;;
		esac
		return
	fi

	latest_url="https://github.com/${REPO}/releases/latest"
	if command -v curl >/dev/null 2>&1; then
		effective="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url")" || err "failed to resolve latest release"
	elif command -v wget >/dev/null 2>&1; then
		effective="$(wget --max-redirect=5 --server-response --spider "$latest_url" 2>&1 | awk '/^[[:space:]]*[Ll]ocation:/{loc=$2} END{sub(/\r$/,"",loc); print loc}')" || err "failed to resolve latest release"
	else
		err "either curl or wget is required"
	fi

	tag="${effective##*/}"
	case "$tag" in
		v*) printf '%s' "$tag" ;;
		*)  err "could not determine latest release tag from ${effective}" ;;
	esac
}

verify_sha256() {
	archive_file="$1"
	checksums_file="$2"
	archive_name="$(basename "$archive_file")"

	expected="$(awk -v name="$archive_name" '$2 == name || $2 == "*"name { print $1; exit }' "$checksums_file")"
	[ -n "$expected" ] || err "checksum entry not found for ${archive_name}"

	if command -v sha256sum >/dev/null 2>&1; then
		actual="$(sha256sum "$archive_file" | awk '{print $1}')"
	elif command -v shasum >/dev/null 2>&1; then
		actual="$(shasum -a 256 "$archive_file" | awk '{print $1}')"
	else
		err "sha256sum or shasum is required to verify download integrity"
	fi

	if [ "$actual" != "$expected" ]; then
		err "SHA-256 mismatch for ${archive_name} (expected ${expected}, got ${actual})"
	fi
}

main() {
	need_cmd uname
	need_cmd tar
	need_cmd awk
	need_cmd install
	need_cmd mktemp

	os="$(detect_os)"
	arch="$(detect_arch)"
	tag="$(resolve_tag)"
	version="${tag#v}"

	# Matches .goreleaser.yaml archive name_template:
	# {{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}.tar.gz
	archive="${BINARY}_${version}_${os}_${arch}.tar.gz"
	base_url="https://github.com/${REPO}/releases/download/${tag}"

	tmpdir="$(mktemp -d)"
	trap 'rm -rf "$tmpdir"' EXIT INT TERM

	printf 'Downloading %s (%s/%s)...\n' "$tag" "$os" "$arch"
	download "${base_url}/${archive}" "${tmpdir}/${archive}"
	download "${base_url}/checksums.txt" "${tmpdir}/checksums.txt"

	verify_sha256 "${tmpdir}/${archive}" "${tmpdir}/checksums.txt"

	tar -xzf "${tmpdir}/${archive}" -C "$tmpdir"
	[ -f "${tmpdir}/${BINARY}" ] || err "binary '${BINARY}' not found in archive"

	mkdir -p "$INSTALL_DIR"
	install -m 0755 "${tmpdir}/${BINARY}" "${INSTALL_DIR}/${BINARY}"

	printf 'Installed %s to %s/%s\n' "$tag" "$INSTALL_DIR" "$BINARY"

	case ":${PATH}:" in
		*":${INSTALL_DIR}:"*) ;;
		*)
			printf 'Note: %s is not in your PATH. Add it to your shell config:\n' "$INSTALL_DIR"
			printf '  export PATH="%s:$PATH"\n' "$INSTALL_DIR"
			;;
	esac
}

main "$@"
