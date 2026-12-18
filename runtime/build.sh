#!/bin/sh
set -eu
cd "$(dirname "$0")"
rm -rf build
mkdir -p build
javac -d build ImmutableIntArray.java
jar cf funny-runtime.jar -C build .
