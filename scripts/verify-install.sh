#!/bin/sh
# Verifies that `herdr plugin install` would work on a clean machine: it
# runs scripts/install.sh where no Go toolchain exists and checks that the
# downloaded binary runs and that its release signature verified
# (bin/install-receipt says "signature verified").
#
#   sh scripts/verify-install.sh 0.1.0 [linux|macos|all] [--allow-unsigned]
#
# --allow-unsigned accepts a release without a verified signature (releases
# before signing started).
#
# linux runs two throwaway debian containers (amd64 and arm64) that clone
# the tag from GitHub; macos clones the tag into a temporary directory and
# runs the script with a PATH that has no Go. Nothing outside the
# containers and that temporary directory is touched, and the directory is
# removed at the end.
#
# HERDR_TG_BASE_URL and HERDR_TG_ALLOW_INSECURE_BASE are passed through, so
# a local snapshot (served over http) can be verified before a tag exists.
#
# The clone runs its own install.sh, here on the machine that holds the
# signing key, so it must be the commit the local tag names (the one
# sign-release signed): a tag moved on GitHub is refused before any of its
# code runs.
set -eu

version=${1:-}
targets=${2:-all}
allow_unsigned=${3:-}
if [ -z "$version" ] || { [ -n "$allow_unsigned" ] && [ "$allow_unsigned" != "--allow-unsigned" ]; }; then
	echo "usage: sh scripts/verify-install.sh <version> [linux|macos|all] [--allow-unsigned]" >&2
	exit 2
fi
# check_receipt <receipt file> fails unless the signature verified.
check_receipt() {
	if [ "$allow_unsigned" = "--allow-unsigned" ]; then
		return 0
	fi
	if ! grep -qx 'signature verified' "$1"; then
		echo "verify: the release signature did not verify ($(grep '^signature' "$1" || echo 'no receipt'))" >&2
		exit 1
	fi
}
repo_url=${HERDR_TG_REPO_URL:-https://github.com/permgps/herdr-telegram-agents}
tag="v${version}"

cd "$(dirname "$0")/.."
if ! commit=$(git rev-parse --verify --quiet "refs/tags/${tag}^{commit}"); then
	echo "verify: no local tag ${tag}; fetch it first (git fetch origin refs/tags/${tag}:refs/tags/${tag}) and check it is the commit you signed" >&2
	exit 1
fi
echo "[FIX] verify: ${tag} must be commit ${commit}"

verify_linux() {
	if ! command -v docker >/dev/null 2>&1; then
		echo "verify: docker is not installed" >&2
		exit 1
	fi
	if ! docker info >/dev/null 2>&1; then
		echo "verify: docker daemon is not running; start Docker Desktop" >&2
		exit 1
	fi
	for arch in amd64 arm64; do
		echo "verify: linux/${arch} in debian:bookworm-slim"
		docker run --rm --platform "linux/${arch}" \
			-e "HERDR_TG_BASE_URL=${HERDR_TG_BASE_URL:-}" \
			-e "HERDR_TG_ALLOW_INSECURE_BASE=${HERDR_TG_ALLOW_INSECURE_BASE:-}" \
			-e "ALLOW_UNSIGNED=${allow_unsigned}" \
			-e "EXPECTED_COMMIT=${commit}" \
			debian:bookworm-slim sh -c "
				set -eu
				apt-get update -qq >/dev/null
				apt-get install -y -qq curl ca-certificates git openssh-client >/dev/null
				git clone --depth 1 --branch ${tag} ${repo_url} /plugin >/dev/null 2>&1
				cd /plugin
				head=\$(git rev-parse HEAD)
				if [ \"\$head\" != \"\$EXPECTED_COMMIT\" ]; then
					echo \"verify: ${tag} on the remote is \$head, the local tag is \$EXPECTED_COMMIT; refusing to run it\" >&2
					exit 1
				fi
				sh scripts/install.sh
				if [ -z \"\$ALLOW_UNSIGNED\" ] && ! grep -qx 'signature verified' bin/install-receipt; then
					echo 'verify: the release signature did not verify' >&2
					exit 1
				fi
			"
		echo "verify: linux/${arch} ok"
	done
}

verify_macos() {
	if [ "$(uname -s)" != "Darwin" ]; then
		echo "verify: not on macOS, skipping the macos target"
		return 0
	fi
	dir=$(mktemp -d)
	# Only this directory is created and removed; nothing else on the host
	# is touched.
	trap 'rm -rf "$dir"' EXIT INT TERM
	echo "verify: macos in $dir"
	git clone --depth 1 --branch "$tag" "$repo_url" "$dir/plugin" >/dev/null 2>&1
	head=$(git -C "$dir/plugin" rev-parse HEAD)
	if [ "$head" != "$commit" ]; then
		echo "verify: ${tag} on the remote is ${head}, the local tag is ${commit}; refusing to run it" >&2
		exit 1
	fi
	env -i HOME="$HOME" PATH=/usr/bin:/bin:/usr/sbin:/sbin \
		HERDR_TG_BASE_URL="${HERDR_TG_BASE_URL:-}" \
		HERDR_TG_ALLOW_INSECURE_BASE="${HERDR_TG_ALLOW_INSECURE_BASE:-}" \
		sh -c "cd '$dir/plugin' && sh scripts/install.sh"
	"$dir/plugin/bin/herdr-tg" version
	check_receipt "$dir/plugin/bin/install-receipt"
	rm -rf "$dir"
	trap - EXIT INT TERM
	echo "verify: macos ok"
}

case "$targets" in
linux) verify_linux ;;
macos) verify_macos ;;
all)
	verify_linux
	verify_macos
	;;
*)
	echo "verify: unknown target $targets (want linux, macos or all)" >&2
	exit 2
	;;
esac

echo "verify: all requested targets ok"
