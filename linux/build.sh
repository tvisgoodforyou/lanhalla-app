#!/bin/sh
# Makes a download for Linux: linux/build.sh <version> <file.tar.gz> [pc|pi]
# pc is for Intel and AMD, pi for every Raspberry Pi.
# It needs Go, curl and GNU tar.
set -eu
version=$1
kind=${3:-pc}
mkdir -p "$(dirname "$2")"
out=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
dir=$work/lanhalla
mkdir -p "$dir"

# Players download this one, and their gaming PC runs Windows.
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o "$work/spelbeeld.exe" ./cmd/spelbeeld

# programs fills a folder with everything for one kind of processor.
programs() { # folder, processor for Go, name and checksum of MediaMTX, the same of cloudflared
  mkdir -p "$1/spelbeeld" "$1/tunnel" "$work/$3"
  # Without cgo the program does not depend on the libraries of one distribution.
  # GOARM=6 also runs on the first Raspberry Pi.
  CGO_ENABLED=0 GOOS=linux GOARCH=$2 GOARM=6 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$1/lanhalla" .
  cp "$work/spelbeeld.exe" "$1/spelbeeld/"
  # MediaMTX, for the game view. A new version also needs new checksums.
  curl -sSfL -o "$work/$3.tar.gz" "https://github.com/bluenviron/mediamtx/releases/download/v1.23.0/mediamtx_v1.23.0_linux_$3.tar.gz"
  echo "$4  $work/$3.tar.gz" | sha256sum -c -
  tar -xzf "$work/$3.tar.gz" -C "$work/$3" mediamtx LICENSE
  mv "$work/$3/mediamtx" "$1/spelbeeld/"
  mv "$work/$3/LICENSE" "$1/spelbeeld/LICENSE-MediaMTX.txt"
  # cloudflared, for a temporary address from home. The same version as for Windows.
  curl -sSfL --retry 5 --retry-all-errors -o "$1/tunnel/cloudflared" "https://github.com/cloudflare/cloudflared/releases/download/2026.12.2/cloudflared-linux-$5"
  echo "$6  $1/tunnel/cloudflared" | sha256sum -c -
  curl -sSfL --retry 5 --retry-all-errors -o "$1/tunnel/LICENSE-cloudflared.txt" https://raw.githubusercontent.com/cloudflare/cloudflared/2026.12.2/LICENSE
}
case $kind in
  pc)
    programs "$dir" amd64 amd64 cd82c51ba450f2a495a54e3a2780c63cfe06fc2686ef453171b71759f1c30bbc \
      amd64 758796d8fdea3c095a6899865e50a7a80b99d12d63a6e0e881ac14dcb1da51c2
    ;;
  pi)
    programs "$dir/program/64" arm64 arm64 012019f4a4b63f3b6a0fded157ec849b0731e16a650e074ce0111f6769dbb8ef \
      arm64 4dcab96c353485a9b7f3919c2762f2875560553469460c821a696b6f16e2d947
    programs "$dir/program/32" arm armv6 46e6d17ab07e13557116c609568a67dedea674c17e5581faad1d6fd69b181e79 \
      arm e175a36a85d351d0eb2078bd1f7b7b1ce65330644ab85ce30849244f4eb60010
    cp linux/start-pi.sh "$dir/lanhalla"
    ;;
  *) echo "unknown kind: $kind" >&2; exit 1 ;;
esac

# guide joins the start for Linux and the part of the guide that is the same.
guide() {
  tr -d '\r' < "packaging/$1" | sed -n "/^$2/,/^$3/p" | sed '$d' > "$work/same"
  [ -s "$work/same" ] || { echo "$1: the shared part was not found" >&2; exit 1; }
  tr -d '\r' < "linux/$1" | cat - "$work/same" > "$dir/$1"
}
guide README.txt 'Letting people sign up in advance' 'Forgot the password'
guide LEESMIJ.txt 'Mensen vooraf laten inschrijven' 'Wachtwoord vergeten'
for f in FROM-HOME.txt VAN-THUIS-UIT.txt LICENCES.txt; do tr -d '\r' < "packaging/$f" > "$dir/$f"; done
cp -r docs/in-pictures "$dir/"

find "$dir" -type d -exec chmod 755 {} +
find "$dir" -type f -exec chmod 644 {} +
find "$dir" -type f \( -name lanhalla -o -name mediamtx -o -name cloudflared \) -exec chmod 755 {} +
tar -czf "$out" --owner=0 --group=0 --numeric-owner --sort=name -C "$work" lanhalla
