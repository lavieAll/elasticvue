#!/bin/sh
set -eu

prefix=/usr/local/bin
binary=""
checksum=""

usage() {
  echo "usage: install.sh [--prefix DIR] [--binary PATH] [--checksum FILE]"
  echo ""
  echo "  --prefix DIR     install directory, default /usr/local/bin"
  echo "  --binary PATH    esctl binary, default is auto detected next to this script"
  echo "  --checksum FILE  sha256 file that must match the binary"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix)
      prefix="$2"
      shift 2
      ;;
    --binary)
      binary="$2"
      shift 2
      ;;
    --checksum)
      checksum="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

if [ -z "$binary" ]; then
  for candidate in "$script_dir/esctl" "$script_dir/../bin/esctl" "$script_dir/../dist/esctl"; do
    if [ -f "$candidate" ]; then
      binary="$candidate"
      break
    fi
  done
fi

if [ -z "$binary" ] || [ ! -f "$binary" ]; then
  echo "esctl binary not found, use --binary PATH" >&2
  exit 2
fi

case "$(uname -s)" in
  Linux) ;;
  *)
    echo "esctl is only tested on linux" >&2
    ;;
esac

if [ -n "$checksum" ]; then
  if ! command -v sha256sum >/dev/null 2>&1; then
    echo "sha256sum is required to verify the checksum" >&2
    exit 2
  fi
  expected=$(cut -d' ' -f1 "$checksum")
  actual=$(sha256sum "$binary" | cut -d' ' -f1)
  if [ "$expected" != "$actual" ]; then
    echo "checksum mismatch: expected $expected got $actual" >&2
    exit 2
  fi
fi

if [ ! -d "$prefix" ]; then
  mkdir -p "$prefix"
fi

install -m 0755 "$binary" "$prefix/esctl"
echo "installed $prefix/esctl"
"$prefix/esctl" version
