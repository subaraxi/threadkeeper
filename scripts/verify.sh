#!/bin/sh
# Rebuild a Threadkeep release from its public source code and check that
# the result is byte-for-byte identical to the program in the release.
#
#   sh verify.sh                  latest release, program for this computer
#   sh verify.sh v1.1.3           a specific release
#   sh verify.sh v1.1.3 windows-amd64
#                                 another platform's program
#                                 (linux-amd64, windows-amd64,
#                                  macos-arm64, macos-amd64)
#
# What it does, all inside one temporary folder that is deleted at the end
# (nothing is installed, nothing outside that folder is changed):
#
#   1. Downloads the release archive and its SHA256SUMS.txt from GitHub and
#      checks the archive against it.
#   2. Downloads Go 1.27.4 from proxy.golang.org (Google's official Go
#      download server) and checks it against the SHA-256 written below.
#   3. Reads which Go version built the release, and lets Go fetch exactly
#      that version (Go checks it against its public checksum database).
#   4. Downloads the release's source code and builds it with the same
#      settings as the release workflow (.github/workflows/release.yml).
#   5. Compares the two programs and prints MATCH or DIFFERENT.
#
# Needs: curl, unzip, tar, and sha256sum or shasum. Releases built before
# v1.1.3 also need git (their programs embed the git commit they were built
# from, which can only be reproduced from a git checkout).
# Downloads about 200 MB and takes a few minutes.

set -eu

REPO="subaraxi/threadkeeper"
BOOT="go1.27.4"

die() { echo "verify: $*" >&2; exit 2; }
need() { command -v "$1" >/dev/null 2>&1 || die "needs '$1', which is not installed"; }

sha256() {
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
    else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

boot_sha() {
    case "$1" in
        linux-amd64)  echo 7ecd542f86ccbbb5017de33ac529872bc48c71f4edb658d63a18d2206f482b9b ;;
        linux-arm64)  echo 7088ab020c533c258eef3c8ba2a30f13749eec2f559d5d452bd0ddd4eafb51d8 ;;
        darwin-amd64) echo c73944a5c8341ad35de6a39e9ffb923109a45c8e94751f417858cfb5bdd058c9 ;;
        darwin-arm64) echo fa86864372c70e6d4c0178d5ac70a819cad023774e5a26d3f955ed3a59c5c290 ;;
        *) die "no Go download for this computer ($1)" ;;
    esac
}

need curl; need unzip; need tar
command -v sha256sum >/dev/null 2>&1 || need shasum

# --- this computer -----------------------------------------------------------
case "$(uname -s)" in
    Linux) host_os=linux ;;
    Darwin) host_os=darwin ;;
    *) die "unsupported system $(uname -s); on Windows use verify.bat" ;;
esac
case "$(uname -m)" in
    x86_64|amd64) host_arch=amd64 ;;
    arm64|aarch64) host_arch=arm64 ;;
    *) die "unsupported processor $(uname -m)" ;;
esac

# --- what to check -------------------------------------------------------------
version="${1:-latest}"
target="${2:-}"
if [ -z "$target" ]; then
    case "$host_os" in
        linux) target=linux-amd64 ;;
        darwin) target="macos-$host_arch" ;;
    esac
fi
case "$target" in
    linux-amd64)   goos=linux;   goarch=amd64; archive=threadkeep-linux-amd64.tar.gz;  prog=threadkeep-linux/threadkeep ;;
    windows-amd64) goos=windows; goarch=amd64; archive=threadkeep-windows-amd64.zip;   prog=threadkeep-windows/threadkeep.exe ;;
    macos-arm64)   goos=darwin;  goarch=arm64; archive=threadkeep-macos-arm64.tar.gz;  prog=threadkeep-macos-arm64/threadkeep ;;
    macos-amd64)   goos=darwin;  goarch=amd64; archive=threadkeep-macos-amd64.tar.gz;  prog=threadkeep-macos-amd64/threadkeep ;;
    *) die "unknown platform '$target' (use linux-amd64, windows-amd64, macos-arm64 or macos-amd64)" ;;
esac

if [ "$version" = latest ]; then
    url=$(curl -sSfLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") \
        || die "could not reach GitHub"
    version="${url##*/}"
fi
case "$version" in v*) ;; *) version="v$version" ;; esac

work=$(mktemp -d "${TMPDIR:-/tmp}/threadkeep-verify.XXXXXX")
cleanup() { chmod -R u+w "$work" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT INT TERM
cd "$work"

echo "Checking Threadkeep $version ($target)"

# --- 1. the release ---------------------------------------------------------------
echo "1/5 Downloading the release and its checksums"
# THREADKEEP_RELEASE_URL is for the release workflow, which checks the files on
# its own machine before they are published.
rel="${THREADKEEP_RELEASE_URL:-https://github.com/$REPO/releases/download/$version}"
curl -sSfLo SHA256SUMS.txt "$rel/SHA256SUMS.txt" || die "release $version not found"
curl -sSfLo "$archive" "$rel/$archive" || die "$archive not found in release $version"
want=$(awk -v f="$archive" '$2 == f { print $1 }' SHA256SUMS.txt)
[ -n "$want" ] || die "$archive is not listed in SHA256SUMS.txt"
got=$(sha256 "$archive")
[ "$got" = "$want" ] || die "$archive does not match SHA256SUMS.txt (download damaged or altered)"
mkdir released
case "$archive" in
    *.zip) unzip -q "$archive" -d released ;;
    *) tar -xzf "$archive" -C released ;;
esac
[ -f "released/$prog" ] || die "unexpected archive layout: released/$prog not found"
released_sha=$(sha256 "released/$prog")

# --- 2. Go itself -----------------------------------------------------------------
echo "2/5 Downloading Go $BOOT from proxy.golang.org"
plat="$host_os-$host_arch"
curl -sSfLo go.zip "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-$BOOT.$plat.zip" \
    || die "could not download Go"
[ "$(sha256 go.zip)" = "$(boot_sha "$plat")" ] || die "the Go download does not match its expected checksum"
unzip -q go.zip -d goboot
goroot="$work/goboot/golang.org/toolchain@v0.0.1-$BOOT.$plat"
chmod -R u+x "$goroot/bin" "$goroot/pkg/tool"
gobin="$goroot/bin/go"

# A clean environment: only what this build needs, so settings on this
# computer (GOFLAGS, GOAMD64, a different GOPROXY, ...) cannot change the
# result.
gorun() {
    env -i PATH="$goroot/bin:/usr/bin:/bin" HOME="$work" TMPDIR="$work" \
        GOENV=off GOPATH="$work/gopath" GOCACHE="$work/cache" \
        GOFLAGS=-modcacherw GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org \
        GOWORK=off GOTOOLCHAIN="${toolchain:-local}" "$@"
}

# --- 3. which Go built the release ------------------------------------------------
echo "3/5 Reading which Go version built the release"
toolchain=$(gorun "$gobin" version "released/$prog" | awk '{ print $NF }')
case "$toolchain" in go1.*) ;; *) die "could not read the Go version from the released program" ;; esac
stamped=no
if gorun "$gobin" version -m "released/$prog" | grep -q 'vcs.revision'; then stamped=yes; fi
echo "    built with $toolchain"

# --- 4. the source, built the same way ------------------------------------------
echo "4/5 Downloading the source code of $version and building it"
if [ "$stamped" = yes ]; then
    need git
    git -c advice.detachedHead=false clone -q --depth 1 --branch "$version" \
        "https://github.com/$REPO.git" src || die "could not download the source code"
    buildvcs=auto
else
    curl -sSfLo src.tar.gz "https://github.com/$REPO/archive/refs/tags/$version.tar.gz" \
        || die "could not download the source code"
    mkdir src && tar -xzf src.tar.gz -C src --strip-components=1
    buildvcs=false
fi
build() {
    (cd src && gorun env CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
        "$gobin" build -trimpath -buildvcs="$buildvcs" -ldflags="$1" -o "$work/rebuilt" ./cmd/threadkeep) \
        || die "the build failed"
    sha256 rebuilt
}
# Releases from v1.1.4 carry their version number (-X main.version=...);
# earlier ones were built without it.
rebuilt_sha=$(build "-s -w -X main.version=$version")
if [ "$rebuilt_sha" != "$released_sha" ]; then
    rebuilt_sha=$(build "-s -w")
fi

# --- 5. compare --------------------------------------------------------------------
echo "5/5 Comparing"
echo "    released program: $released_sha"
echo "    rebuilt program:  $rebuilt_sha"
if [ "$released_sha" = "$rebuilt_sha" ]; then
    echo
    echo "MATCH: the program in Threadkeep $version ($target) is exactly what its"
    echo "public source code builds to. Nothing was added or changed."
    exit 0
fi
echo
echo "DIFFERENT: the released program does not match a rebuild from source."
echo "Please report it as described in https://github.com/$REPO/blob/main/SECURITY.md"
exit 1
