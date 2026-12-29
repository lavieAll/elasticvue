#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
status=0

echo "== scanning for private keys and aws access keys"
if grep -RInE --exclude='*_test.go' --exclude-dir=testdata --exclude-dir=.git \
  'BEGIN [A-Z ]*PRIVATE KEY|AKIA[0-9A-Z]{16}' "$root/cli" "$root/docs/cli" 2>/dev/null; then
  echo "found key material" >&2
  status=1
fi

echo "== scanning for logging of credentials"
if grep -RInE --exclude='*_test.go' --exclude-dir=testdata --exclude-dir=.git \
  '(Print|Printf|Println|Fprint|Fprintf|Fprintln).*(Password|password|SecretKey|APIKey|Authorization)' "$root/cli" 2>/dev/null; then
  echo "found credential logging" >&2
  status=1
fi

echo "== scanning for plaintext argv credential flags"
if grep -RInE --exclude='*_test.go' --exclude-dir=.git 'StringVar.*"(password|api-key|secret-key)"' "$root/cli/internal/cli" 2>/dev/null; then
  echo "found argv credential flag, credentials must come from stdin or environment" >&2
  status=1
fi

if [ "$status" -eq 0 ]; then
  echo "leak scan passed"
fi
exit "$status"
