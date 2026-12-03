#!/bin/sh
# Rebuilds a release from the local tag and checks that every binary in its
# checksums.txt is byte for byte what this machine builds:
#
#   sh scripts/check-release-build.sh <tag> <commit> <checksums.txt>
#
# sign-release runs it before the offline key signs anything, so the
# signature attests "built from <commit>", not only "these are the hashes CI
# uploaded": a release whose binaries were replaced on GitHub, or built by a
# tampered workflow or toolchain, does not match and is never signed.
#
# The build repeats .goreleaser.yaml: a clean clone of the tag (Go stamps the
# module version and the VCS revision from it), CGO_ENABLED=0, -trimpath,
# -ldflags "-s -w -X main.version=<version>", and the Go release go.mod
# names, which is the one setup-go installs in the release workflow
# (GOTOOLCHAIN fetches it when the local go is another). The script refuses
# a tag whose .goreleaser.yaml no longer has these settings, so a change
# there has to be made here too.
set -eu

tag=${1:-}
commit=${2:-}
sums=${3:-}
if [ -z "$tag" ] || [ -z "$commit" ] || [ ! -f "$sums" ]; then
	echo "usage: sh scripts/check-release-build.sh <tag> <commit> <checksums.txt>" >&2
	exit 2
fi
version=${tag#v}

cd "$(dirname "$0")/.."
if ! command -v go >/dev/null 2>&1; then
	echo "check-build: go is required to rebuild the release" >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

# A clean clone of the local tag: never the remote, never the working tree.
git clone --quiet --no-local --branch "$tag" "$(pwd)" "$work/src" 2>/dev/null
head=$(git -C "$work/src" rev-parse HEAD)
if [ "$head" != "$commit" ]; then
	echo "check-build: the local tag ${tag} is ${head}, expected ${commit}" >&2
	exit 1
fi

for line in '    flags: [-trimpath]' '      - CGO_ENABLED=0' '      - -s -w -X main.version={{ .Version }}' '    main: ./cmd/herdr-tg'; do
	if ! grep -qxF "$line" "$work/src/.goreleaser.yaml"; then
		echo "check-build: .goreleaser.yaml at ${tag} no longer has \"${line# *}\"; update scripts/check-release-build.sh to build the same way" >&2
		exit 1
	fi
done

gover=$(sed -n 's/^toolchain go\([0-9][0-9.]*\)$/\1/p' "$work/src/go.mod")
if [ -z "$gover" ]; then
	gover=$(sed -n 's/^go \([0-9][0-9.]*\)$/\1/p' "$work/src/go.mod")
fi
if [ -z "$gover" ]; then
	echo "check-build: go.mod at ${tag} names no Go version" >&2
	exit 1
fi
echo "[FIX] check-build: rebuilding ${tag} (${commit}) with go${gover}"

mkdir "$work/out"
failed=0
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do
	goos=${target%/*}
	goarch=${target#*/}
	asset="herdr-tg_${goos}_${goarch}"
	if [ "$goos" = windows ]; then
		asset="${asset}.exe"
	fi
	(
		cd "$work/src"
		env -u GOFLAGS -u GOAMD64 -u GOARM64 -u GOEXPERIMENT -u GOEXE \
			GOTOOLCHAIN="go${gover}" CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
			go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$work/out/${asset}" ./cmd/herdr-tg
	)
	want=$(awk -v a="$asset" '$2 == a { print $1 }' "$sums")
	got=$(shasum -a 256 "$work/out/${asset}" | awk '{ print $1 }')
	if [ -z "$want" ] || [ "$want" != "$got" ]; then
		echo "check-build: ${asset} does not match: checksums.txt has ${want:-nothing}, this machine builds ${got}" >&2
		failed=1
	else
		echo "check-build: ${asset} ok"
	fi
done
if [ "$failed" != 0 ]; then
	echo "check-build: the published binaries are not what ${tag} builds; do not sign this release" >&2
	exit 1
fi
echo "check-build: all five binaries match ${tag}"
