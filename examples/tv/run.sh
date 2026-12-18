#!/bin/sh
# Массовая translation validation: SMT-LIB для пар блоков до/после оптимизации.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$ROOT"

if ! command -v z3 >/dev/null 2>&1; then
    echo "z3 not found in PATH: .smt2 files will be generated but not checked (install: brew install z3)" >&2
fi

TMP=$(mktemp -d "${TMPDIR:-/tmp}/funny-tv.XXXXXX")
trap 'rm -rf "$TMP"' EXIT INT TERM
fail=0

for file in \
    examples/hw4/arithmetic.funny \
    examples/fin/arithmetic.funny \
    examples/fin/control.funny \
    examples/fin/multireturn.funny
do
    name=$(printf '%s' "$file" | tr '/.' '__')
    dir="$TMP/$name"
    mkdir -p "$dir"
    echo "== validate $file"
    if ! go run ./cmd/compiler validate "$file" -o "$dir"; then
        fail=1
    fi
done

echo "== validate --corrupt examples/hw4/arithmetic.funny (expect sat)"
corrupt_dir="$TMP/corrupt"
mkdir -p "$corrupt_dir"
if command -v z3 >/dev/null 2>&1; then
    set +e
    out=$(go run ./cmd/compiler validate examples/hw4/arithmetic.funny --corrupt -o "$corrupt_dir" 2>&1)
    code=$?
    set -e
    printf '%s\n' "$out"
    if [ "$code" -eq 0 ]; then
        echo "ERROR: --corrupt unexpectedly passed translation validation" >&2
        fail=1
    fi
    if ! printf '%s\n' "$out" | grep -q "sat (COUNTEREXAMPLE:"; then
        echo "ERROR: --corrupt did not report sat with a model" >&2
        fail=1
    fi
else
    if ! go run ./cmd/compiler validate examples/hw4/arithmetic.funny --corrupt -o "$corrupt_dir"; then
        fail=1
    fi
fi

exit "$fail"
