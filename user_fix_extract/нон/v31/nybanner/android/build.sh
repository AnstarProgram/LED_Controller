#!/usr/bin/env bash
# Сборка NYBanner.apk без Android Studio. Нужны JDK 17 и Android SDK 34.
set -euo pipefail
SDK="${ANDROID_SDK_ROOT:-/home/user/tools/android-sdk}"
JAVA_HOME="${JAVA_HOME:-/home/user/tools/jdk}"
BT="$SDK/build-tools/34.0.0"
PLATFORM="$SDK/platforms/android-34/android.jar"
export JAVA_HOME; PATH="$JAVA_HOME/bin:$PATH"

[ -f "$PLATFORM" ] || { echo "Нет $PLATFORM"; exit 1; }

rm -rf build && mkdir -p build/compiled build/dex build/apk

echo "[1/6] javac"
javac --release 11 -encoding UTF-8 -classpath "$PLATFORM" -d build/compiled MainActivity.java

echo "[2/6] d8"
"$BT/d8" --lib "$PLATFORM" --release --min-api 21 --output build/dex \
  $(find build/compiled -name '*.class')

echo "[3/6] aapt2 link"
"$BT/aapt2" link -o build/apk/base.apk -I "$PLATFORM" \
  --manifest AndroidManifest.xml \
  --min-sdk-version 21 --target-sdk-version 33 \
  --version-code 3 --version-name 3.0

echo "[4/6] classes.dex"
cp build/apk/base.apk build/apk/unsigned.apk
( cd build/dex && zip -q -X ../apk/unsigned.apk classes.dex )

echo "[5/6] zipalign"
"$BT/zipalign" -f -p 4 build/apk/unsigned.apk build/apk/aligned.apk

echo "[6/6] sign"
[ -f keystore.jks ] || "$JAVA_HOME/bin/keytool" -genkeypair -v \
  -keystore keystore.jks -storepass nybanner -keypass nybanner \
  -alias nybanner -keyalg RSA -keysize 2048 -validity 10000 \
  -dname "CN=NYBanner, OU=School, O=NYBanner, L=School, C=RU" >/dev/null 2>&1

"$BT/apksigner" sign --ks keystore.jks --ks-pass pass:nybanner \
  --key-pass pass:nybanner --ks-key-alias nybanner \
  --out NYBanner.apk build/apk/aligned.apk

"$BT/apksigner" verify --print-certs NYBanner.apk | head -2
ls -lh NYBanner.apk
