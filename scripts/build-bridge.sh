#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
javac=javac
java=java
jar=jar
if [ -n "${JAVA_HOME:-}" ]; then
    javac=$JAVA_HOME/bin/javac
    java=$JAVA_HOME/bin/java
    jar=$JAVA_HOME/bin/jar
fi
if [ "${1:-}" = --fetch-r8 ] && [ ! -s .tools/r8.jar ]; then
    mkdir -p .tools
    curl -fLsS https://dl.google.com/dl/android/maven2/com/android/tools/r8/8.7.18/r8-8.7.18.jar -o .tools/r8.jar.tmp
    mv .tools/r8.jar.tmp .tools/r8.jar
fi
d8=${D8_BIN:-}
if [ -z "$d8" ]; then d8=$(command -v d8 || true); fi
if [ -z "$d8" ]; then
    for sdk in "${ANDROID_HOME:-}" "${ANDROID_SDK_ROOT:-}"; do
        [ -n "$sdk" ] || continue
        for tool in "$sdk"/build-tools/*/d8; do
            if [ -x "$tool" ]; then d8=$tool; fi
        done
    done
fi
rm -rf build/bridge-stubs build/bridge-classes
mkdir -p build/bridge-stubs build/bridge-classes
find bridge/stubs -name '*.java' > build/stubs.list
"$javac" --release 11 -d build/bridge-stubs @build/stubs.list
"$javac" --release 11 -classpath build/bridge-stubs -d build/bridge-classes bridge/src/com/nearspot/Bridge.java
"$jar" cf build/bridge-input.jar -C build/bridge-classes .
set -- --release --min-api 29 --classpath build/bridge-stubs --output build/bridge.jar build/bridge-input.jar
if [ -n "$d8" ]; then "$d8" "$@"
elif [ -s .tools/r8.jar ]; then "$java" -cp .tools/r8.jar com.android.tools.r8.D8 "$@"
else echo 'Missing d8. Run scripts/build-bridge.sh --fetch-r8.' >&2; exit 1
fi
unzip -Z1 build/bridge.jar | grep -qx classes.dex
