#!/bin/sh
# Starts Lanhalla on a Raspberry Pi: the program for its processor and system.
dir=$(dirname "$(readlink -f "$0")")/program
case $(uname -m) in
  aarch64 | arm64) exec "$dir/64/lanhalla" "$@" ;;
  arm*) exec "$dir/32/lanhalla" "$@" ;;
esac
echo "This download is for a Raspberry Pi. For a PC, use lanhalla-linux.tar.gz." >&2
echo "Deze download is voor een Raspberry Pi. Neem voor een pc lanhalla-linux.tar.gz." >&2
exit 1
