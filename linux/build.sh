#!/bin/sh
# Makes the download for Linux: linux/build.sh <version> <file.tar.gz>
# It needs Go, curl and GNU tar.
set -eu
version=$1
mkdir -p "$(dirname "$2")"
out=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
dir=$work/lanhalla
mkdir -p "$dir/spelbeeld" "$work/mediamtx"

# MediaMTX, for the game view. A new version also needs a new checksum.
curl -sSfL -o "$work/mediamtx.tar.gz" https://github.com/bluenviron/mediamtx/releases/download/v1.23.0/mediamtx_v1.23.0_linux_amd64.tar.gz
echo "cd82c51ba450f2a495a54e3a2780c63cfe06fc2686ef453171b71759f1c30bbc  $work/mediamtx.tar.gz" | sha256sum -c -
tar -xzf "$work/mediamtx.tar.gz" -C "$work/mediamtx" mediamtx LICENSE
mv "$work/mediamtx/mediamtx" "$dir/spelbeeld/"
mv "$work/mediamtx/LICENSE" "$dir/spelbeeld/LICENSE-MediaMTX.txt"

# Without cgo the program does not depend on the libraries of one distribution.
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/lanhalla" .
# Players download this one, and their gaming PC runs Windows.
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o "$dir/spelbeeld/spelbeeld.exe" ./cmd/spelbeeld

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
chmod 755 "$dir/lanhalla" "$dir/spelbeeld/mediamtx"
tar -czf "$out" --owner=0 --group=0 --numeric-owner --sort=name -C "$work" lanhalla
