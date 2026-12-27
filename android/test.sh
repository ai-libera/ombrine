#!/bin/sh
# android/test.sh: run the Android shell's host-JDK tests and API-guard check.
#
#   ANDROID_SDK=/path/to/sdk android/test.sh
#
# Compiles android/shell/src against android.jar (Java 8 target), verifies
# that every API > minSdk reference is guarded by Build.VERSION.SDK_INT
# (including the checker's own self-tests), and runs the host-JDK unit tests
# under android/shell/test/ and android/shell/tests/location/.
set -eu

export LC_ALL=C TZ=UTC

repo=$(cd "$(dirname "$0")/.." && pwd)
: "${ANDROID_SDK:?set ANDROID_SDK to the Android SDK root}"
PLATFORM=${PLATFORM:-android-37.0}
OUT=${OUT:-$repo/android/out/test}
AJ=$ANDROID_SDK/platforms/$PLATFORM/android.jar
API_XML=$ANDROID_SDK/platforms/$PLATFORM/data/api-versions.xml

for f in "$AJ" "$API_XML"; do
  test -e "$f" || { echo "test.sh: missing $f (PLATFORM=$PLATFORM)" >&2; exit 1; }
done
for cmd in javac java python3; do
  command -v "$cmd" >/dev/null || { echo "test.sh: $cmd is required" >&2; exit 1; }
done

classes=$OUT/classes
testclasses=$OUT/testclasses
mkdir -p "$classes" "$testclasses" "$OUT/api" "$OUT/location"

echo "javac shell (Java 8 against $PLATFORM)"
javac -nowarn -Xlint:-options -encoding UTF-8 -source 8 -target 8 -bootclasspath "$AJ" -d "$classes" \
    $(find "$repo/android/shell/src" -name '*.java' | sort)

echo "check-api"
python3 "$repo/android/check-api.py" \
    --sdk "$ANDROID_SDK" --platform "$PLATFORM" \
    --manifest "$repo/android/shell/AndroidManifest.xml" \
    --src "$repo/android/shell/src" \
    --classes "$classes" \
    --work "$OUT/api" \
    --self-test

echo "javac host tests"
javac -nowarn -Xlint:-options -encoding UTF-8 -source 8 -target 8 -cp "$classes:$AJ" -d "$testclasses" \
    $(find "$repo/android/shell/test" -name '*Test.java' | sort)

for f in $(find "$repo/android/shell/test" -name '*Test.java' | sort); do
  name=$(basename "$f" .java)
  echo "run $name"
  java -ea -cp "$testclasses:$classes" "org.ombrine.browser.$name"
done

echo "run location coordinator test"
python3 "$repo/android/shell/tests/location/run.py" "$OUT/location"
