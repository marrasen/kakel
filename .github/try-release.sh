#!/bin/sh
# Tries a built release as somebody with a server would: in a clean Debian
# with no screen and no display libraries, install.sh installs it, and the
# kakel it installed says its version and runs kakel -serve.
#
#	.github/try-release.sh dist v1.2.3
#
# It tries the archive for the processor it runs on. Nothing is fetched
# from GitHub: in the container curl is a script that gives out dist.
set -eu

if [ "${1:-}" != inside ]; then
	here=$(cd "$(dirname "$0")/.." && pwd)
	dist=$(cd "$1" && pwd)
	exec docker run --rm --network none -v "$here:/src:ro" -v "$dist:/dist:ro" debian:stable-slim \
		sh /src/.github/try-release.sh inside "$2"
fi
version=$2

# From here on it runs in the container: as root first, then as a user.
if [ "$(id -u)" = 0 ]; then
	useradd -m robin
	cat >/usr/local/bin/curl <<'CURL'
#!/bin/sh
# Answers what install.sh asks GitHub, from /dist.
out=
for a; do
	[ "${before:-}" = -o ] && out=$a
	before=$a
done
case $a in
https://api.github.com/*) printf '{\n  "tag_name": "%s",\n}\n' "$VERSION" ;;
*/releases/download/"$VERSION"/*) cp "/dist/${a##*/}" "$out" ;;
*) echo "curl: nothing at $a" >&2; exit 22 ;;
esac
CURL
	chmod +x /usr/local/bin/curl
	exec su robin -c "VERSION='$version' sh /src/.github/try-release.sh inside '$version'"
fi

echo "== $(uname -m), $(. /etc/os-release; echo "$PRETTY_NAME")"
if ldconfig -p 2>/dev/null | grep -E 'libX11|libwayland|libGL|libEGL'; then
	echo "this container has display libraries, so it proves nothing" >&2
	exit 1
fi
[ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]

echo "== install.sh"
sh /src/install.sh
kakel=$HOME/.local/bin/kakel

echo "== kakel -version"
said=$("$kakel" -version)
echo "$said"
[ "$said" = "kakel $version" ]

echo "== kakel -serve"
# A key to let in. Nobody has its private half.
echo "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f test" >"$HOME/try.pub"
"$kakel" -serve -port 47321 -allow "$HOME/try.pub" >"$HOME/serve.log" 2>&1 &
pid=$!
tries=0
until grep -q "is serving Everything" "$HOME/serve.log"; do
	tries=$((tries + 1))
	if [ "$tries" -gt 60 ] || ! kill -0 "$pid" 2>/dev/null; then
		cat "$HOME/serve.log"
		echo "kakel -serve did not start" >&2
		exit 1
	fi
	sleep 1
done
# It answers as an SSH server, and is still there a while later.
banner=$(timeout 10 bash -c 'exec 3<>/dev/tcp/127.0.0.1/47321; head -c 8 <&3')
sleep 5
kill -0 "$pid"
echo "== install.sh again, as an update does, while kakel -serve runs"
sh /src/install.sh
kill -0 "$pid"
kill "$pid"
wait "$pid" || true
cat "$HOME/serve.log"
echo "it answered: $banner"
[ "$banner" = SSH-2.0- ]
if grep -iE "couldn't|panic" "$HOME/serve.log"; then
	echo "kakel -serve started with something wrong" >&2
	exit 1
fi
echo "== all is well"
