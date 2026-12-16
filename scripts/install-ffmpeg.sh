#!/usr/bin/env bash
# Install a static ffmpeg/ffprobe build from the gtsteffaniak/ffmpeg releases.
# Avoids distro packages so CI does not depend on apt mirrors being healthy.
#
# On macOS (and when FFMPEG_FORCE_INSTALL is not set), skips download if working
# ffmpeg/ffprobe are already on PATH. Linux CI should set FFMPEG_FORCE_INSTALL=1
# when a pinned version is required regardless of distro ffmpeg.
#
# Usage: scripts/install-ffmpeg.sh [version] [dest]
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=ffmpeg-path.sh
source "$SCRIPT_DIR/ffmpeg-path.sh"

VERSION="${1:-${FFMPEG_VERSION:-9.0.2}}"
DEST="${2:-${FFMPEG_INSTALL_DIR:-$HOME/ffmpeg-$VERSION}}"
export FFMPEG_DIR="${FFMPEG_DIR:-$DEST}"

use_path_ffmpeg() {
	local ff fp ff_dir fp_dir
	ff=$(command -v ffmpeg 2>/dev/null || true)
	fp=$(command -v ffprobe 2>/dev/null || true)
	if ! ffmpeg_binary_usable "$ff" || ! ffmpeg_binary_usable "$fp"; then
		return 1
	fi
	ff_dir=$(cd "$(dirname "$ff")" && pwd)
	fp_dir=$(cd "$(dirname "$fp")" && pwd)
	if [[ "$ff_dir" != "$fp_dir" ]]; then
		return 1
	fi
	if ! ffmpeg_pair_matches_version "$ff" "$fp" "$VERSION"; then
		return 1
	fi
	echo "Using ffmpeg $VERSION from PATH: $ff"
	ffmpeg_version_first_line "$ff"
	ffmpeg_version_first_line "$fp"
	return 0
}

# elf_machine prints the ELF e_machine of a 64-bit little-endian binary
# (62 = x86-64, 183 = aarch64), or nothing when the file is not one.
elf_machine() {
	local hex
	hex=$(od -An -tx1 -j18 -N2 "$1" 2>/dev/null | tr -d ' 
')
	[[ ${#hex} -eq 4 ]] || return 0
	printf '%d
' "$((16#${hex:2:2}${hex:0:2}))"
}

# The gtsteffaniak/ffmpeg v9.0.2 linux-arm64 release archives contain x86-64
# binaries (identical to the amd64 archive), which fail on arm64 with
# "Exec format error". Until a real arm64 build is published, install the
# x86-64 binaries and run them through qemu-x86_64-static: each original is
# moved to <name>.x86_64 and <name> becomes a small wrapper script.
install_x86_64_emulation() {
	if command -v qemu-x86_64-static >/dev/null 2>&1; then
		return 0
	fi
	echo "Installing qemu-user-static to run the x86-64 ffmpeg build on $(uname -m)" >&2
	if command -v sudo >/dev/null 2>&1; then
		sudo apt-get update -qq && sudo apt-get install -y -qq qemu-user-static
	else
		apt-get update -qq && apt-get install -y -qq qemu-user-static
	fi
	command -v qemu-x86_64-static >/dev/null 2>&1 || {
		echo "qemu-x86_64-static is required to run the x86-64 ffmpeg build on $(uname -m)" >&2
		return 1
	}
}

wrap_x86_64_binaries() {
	local name
	install_x86_64_emulation || exit 1
	for name in ffmpeg ffprobe; do
		if [[ ! -e "$DEST/$name.x86_64" ]]; then
			mv "$DEST/$name" "$DEST/$name.x86_64"
		fi
		cat >"$DEST/$name" <<EOF
#!/bin/sh
# Runs the x86-64 $name through qemu-x86_64-static (see scripts/install-ffmpeg.sh).
exec qemu-x86_64-static "$DEST/$name.x86_64" "\$@"
EOF
		chmod +x "$DEST/$name"
	done
}

# ensure_runnable checks that the installed ffmpeg and ffprobe run on this
# host, wraps them for qemu when an arm64 host got the x86-64 build, and
# fails otherwise.
ensure_runnable() {
	if ffmpeg_binary_usable "$DEST/ffmpeg" && ffmpeg_binary_usable "$DEST/ffprobe"; then
		return 0
	fi
	if [[ "$(uname -m)" == "aarch64" || "$(uname -m)" == "arm64" ]] &&
		[[ "$(elf_machine "$DEST/ffmpeg")" == "62" || "$(elf_machine "$DEST/ffmpeg.x86_64")" == "62" ]]; then
		echo "ffmpeg at $DEST is an x86-64 build on $(uname -m); using qemu-x86_64-static" >&2
		wrap_x86_64_binaries
	fi
	if ! ffmpeg_binary_usable "$DEST/ffmpeg" || ! ffmpeg_binary_usable "$DEST/ffprobe"; then
		echo "ffmpeg/ffprobe at $DEST do not run on $(uname -m):" >&2
		"$DEST/ffmpeg" -version >&2 || true
		exit 1
	fi
}

if [[ "${FFMPEG_FORCE_INSTALL:-}" != "1" ]]; then
	if [[ "$(uname -s)" == "Darwin" ]]; then
		if prepend_ffmpeg_to_path && use_path_ffmpeg; then
			exit 0
		fi
	elif use_path_ffmpeg; then
		exit 0
	fi
fi

case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*)
	echo "unsupported architecture: $(uname -m)" >&2
	exit 1
	;;
esac

if [[ "$(uname -s)" != "Linux" ]]; then
	echo "Static ffmpeg releases are Linux-only; install ffmpeg locally (e.g. Homebrew) or set FFMPEG_DIR / FFMPEG_PATH." >&2
	exit 1
fi

TARBALL="ffmpeg-${VERSION}-linux-${ARCH}.tar.gz"
URL="https://github.com/gtsteffaniak/ffmpeg/releases/download/v${VERSION}/${TARBALL}"

mkdir -p "$DEST"
if ffmpeg_binary_usable "$DEST/ffmpeg" && ffmpeg_binary_usable "$DEST/ffprobe"; then
	if ffmpeg_pair_matches_version "$DEST/ffmpeg" "$DEST/ffprobe" "$VERSION"; then
		echo "Static ffmpeg $VERSION ($ARCH) already present at $DEST"
		ensure_runnable
		ffmpeg_version_first_line "$DEST/ffmpeg"
		ffmpeg_version_first_line "$DEST/ffprobe"
		exit 0
	fi
	echo "Replacing ffmpeg at $DEST (version mismatch with requested $VERSION)" >&2
	rm -f "$DEST/ffmpeg" "$DEST/ffprobe"
fi

echo "Downloading $URL"
curl -fsSL --retry 3 --retry-delay 2 "$URL" -o "$DEST/$TARBALL"
tar -xzf "$DEST/$TARBALL" -C "$DEST"
rm -f "$DEST/$TARBALL"
chmod +x "$DEST/ffmpeg" "$DEST/ffprobe"
ensure_runnable

ffmpeg_version_first_line "$DEST/ffmpeg"
ffmpeg_version_first_line "$DEST/ffprobe"

if [[ -n "${GITHUB_PATH:-}" ]]; then
	echo "$DEST" >>"$GITHUB_PATH"
fi
echo "Installed static ffmpeg $VERSION ($ARCH) to $DEST"
