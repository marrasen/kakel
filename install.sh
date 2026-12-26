#!/bin/sh
# Installs the newest kakel for you alone, with no root:
#
#   curl -fsSL https://raw.githubusercontent.com/marrasen/kakel/main/install.sh | sh
#
# With KAKEL_BETA=1 it takes the newest beta, where one is newer than the
# newest release, and the installed kakel goes on taking betas:
#
#   curl -fsSL https://raw.githubusercontent.com/marrasen/kakel/main/install.sh | KAKEL_BETA=1 sh
#
# It fetches the newest release, checks it against SHA256SUMS, and has
# kakel install itself into ~/.local/share/kakel, with a desktop file
# and a link at ~/.local/bin/kakel.
set -eu

arch=
case "$(uname -s)/$(uname -m)" in
Linux/x86_64 | Linux/amd64) arch=amd64 ;;
Linux/aarch64 | Linux/arm64) arch=arm64 ;;
esac
# A Raspberry Pi can run a 32-bit system on a 64-bit kernel, whose name
# is all uname tells.
if [ -n "$arch" ] && [ "$(getconf LONG_BIT 2>/dev/null || echo 64)" = 32 ]; then
	echo "kakel needs a 64-bit system; this one is 32-bit, on a 64-bit kernel ($(uname -m)). On a Raspberry Pi, install the 64-bit Raspberry Pi OS." >&2
	exit 1
fi
case $arch in
"")
	echo "kakel's releases are for Linux on amd64 and arm64, both 64-bit; this is $(uname -s) on $(uname -m)." >&2
	echo "Build it from source instead: https://github.com/marrasen/kakel/blob/main/BUILDING.md" >&2
	exit 1
	;;
esac

# GitHub's latest is never a beta; the list has them, newest first.
from=releases/latest
[ "${KAKEL_BETA:-}" = 1 ] && from=releases
tag=$(curl -fsSL "https://api.github.com/repos/marrasen/kakel/$from" |
	sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
[ -n "$tag" ] || { echo "Couldn't find the newest release." >&2; exit 1; }
name="kakel_${tag}_linux_${arch}.tar.gz"
base="https://github.com/marrasen/kakel/releases/download/$tag"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "Fetching kakel $tag..."
curl -fsSL -o "$tmp/$name" "$base/$name" || {
	if [ "$arch" = arm64 ] && [ "${KAKEL_BETA:-}" != 1 ]; then
		echo "kakel $tag has no program for arm64 yet. A beta may: run this again with KAKEL_BETA=1, as in: curl -fsSL https://raw.githubusercontent.com/marrasen/kakel/main/install.sh | KAKEL_BETA=1 sh" >&2
		exit 1
	fi
	echo "The newest release, $tag, has no $name. It may be from before kakel could install itself: wait for a newer release, or build it from source." >&2
	exit 1
}
curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS"
(cd "$tmp" && grep " \*\{0,1\}$name\$" SHA256SUMS | sha256sum -c -)
tar xzf "$tmp/$name" -C "$tmp" kakel
"$tmp/kakel" -install || {
	status=$?
	# The shell's word for a program whose loader is not there.
	[ "$status" != 127 ] || echo "This system can't run kakel: it needs the GNU C library (glibc), which Alpine Linux does not have." >&2
	exit "$status"
}
# A first ~/.local/bin is put on PATH at the next login, not in this shell,
# and an older kakel elsewhere on PATH would start in its place.
if [ -x "$HOME/.local/bin/kakel" ] && [ "$(command -v kakel || :)" != "$HOME/.local/bin/kakel" ]; then
	echo "This shell doesn't find kakel yet: type ~/.local/bin/kakel for now. After you log in again, kakel alone works."
fi
