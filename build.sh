#!/bin/bash
# The files of a release, into dist/: ./build.sh <version>. A Mac makes the one for Macs, any other system all the rest.
set -euo pipefail
cd "$(dirname "$0")"; version=${1:?version}
rm -rf dist; mkdir -p dist
flags="-s -w -X main.version=$version"
if [ "$(uname)" = Darwin ]; then
  app=dist/IdleRelay.app/Contents; mkdir -p $app/MacOS $app/Resources dist/icon.iconset
  export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0
  GOARCH=amd64 CGO_CFLAGS='-arch x86_64' CGO_LDFLAGS='-arch x86_64' go build -trimpath -ldflags "$flags" -o dist/intel .
  GOARCH=arm64 CGO_CFLAGS='-arch arm64' CGO_LDFLAGS='-arch arm64' go build -trimpath -ldflags "$flags" -o dist/apple .
  lipo -create -output $app/MacOS/IdleRelay dist/intel dist/apple
  for s in 16 32 128 256 512; do sips -z $s $s assets/app.png --out dist/icon.iconset/icon_${s}x$s.png > /dev/null; done
  iconutil -c icns -o $app/Resources/IdleRelay.icns dist/icon.iconset
  cat > $app/Info.plist <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>IdleRelay</string><key>CFBundleExecutable</key><string>IdleRelay</string><key>CFBundleIdentifier</key><string>net.xfirebox.idle-relay</string>
<key>CFBundleIconFile</key><string>IdleRelay</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>$version</string><key>CFBundleVersion</key><string>$version</string>
<key>LSMinimumSystemVersion</key><string>12.0</string><key>NSHighResolutionCapable</key><true/>
<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict></plist>
PLIST
  codesign --force --deep -s - dist/IdleRelay.app # without a certificate, but Apple chips want some signature
  (cd dist && ditto -c -k --keepParent IdleRelay.app idle-relay-mac.zip); rm -r dist/intel dist/apple dist/icon.iconset
else
  one() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 GOARM=${5:-} go build -trimpath -ldflags "$flags ${4:-}" -o "$3" .; }
  # The icon and the version that Windows shows.
  (cd winres && go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --out ../rsrc --arch amd64 --product-version "$version" --file-version "$version")
  one windows amd64 dist/idle-relay-windows.exe '-H windowsgui'
  one linux amd64 dist/idle-relay-linux
  one linux arm64 dist/idle-relay-pi
  one linux arm dist/idle-relay-pi-32bit '' 6
fi
