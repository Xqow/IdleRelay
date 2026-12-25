#!/bin/bash
# All files of a release: ./build.sh <version>. The same version and Go give the same files, except for the zip.
set -euo pipefail
cd "$(dirname "$0")"; version=${1:?version}
rm -rf dist; mkdir -p dist/work
one() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 GOARM=${5:-} go build -trimpath -ldflags "-s -w -X main.version=$version ${4:-}" -o "$3" .; }
one windows amd64 dist/afk-relay-windows.exe '-H windowsgui'
one linux amd64 dist/afk-relay-linux
one linux arm64 dist/afk-relay-pi
one linux arm dist/afk-relay-pi-32bit '' 6
one darwin amd64 dist/work/intel
one darwin arm64 dist/work/apple
# One file for both kinds of Mac: the two programs behind a short list of where they are.
python3 - <<'PY'
import struct, zipfile
parts, at, head, body = [(0x01000007, 3, 'intel'), (0x0100000C, 0, 'apple')], 1 << 14, struct.pack('>II', 0xCAFEBABE, 2), b''
for cpu, sub, name in parts:
    data = open('dist/work/' + name, 'rb').read()
    start = at + len(body)
    head += struct.pack('>IIIII', cpu, sub, start, len(data), 14)
    body += data + b'\0' * (-len(data) % (1 << 14))
info = zipfile.ZipInfo('AfkRelay', (2026, 1, 1, 0, 0, 0))
info.create_system, info.external_attr, info.compress_type = 3, 0o100755 << 16, zipfile.ZIP_DEFLATED
with zipfile.ZipFile('dist/afk-relay-mac.zip', 'w') as z: z.writestr(info, head.ljust(at, b'\0') + body)
PY
rm -r dist/work
(cd dist && sha256sum afk-relay-* > SHA256SUMS && ls -la)
