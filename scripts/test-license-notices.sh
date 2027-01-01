#!/bin/sh
set -eu

script=$(pwd)/scripts/license-notices.py
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
export CGO_ENABLED=0 GOPROXY=off GOSUMDB=off GOWORK=off
mkdir -p leaf/fonts gui gate
cat > go.mod <<'MOD'
module example.test/notices

go 1.20

require example.test/leaf v0.1.0

replace example.test/leaf => ./leaf
MOD
printf 'module example.test/leaf\n\ngo 1.20\n' > leaf/go.mod
cat > leaf/leaf.go <<'GO'
package leaf
import _ "embed"
//go:embed fonts/asset.txt
var Asset string
GO
printf 'test fixture\n' > leaf/fonts/asset.txt
printf 'package main\nfunc main() {}\n' > gui/main.go
printf 'package main\nimport "example.test/leaf"\nfunc main() { println(leaf.Asset) }\n' > gate/main.go

"${GO:-go}" build -o chairlift ./gui
"${GO:-go}" build -o chairlift-first-run ./gate
python3 "$script" --after-build target ./chairlift
if python3 "$script" --after-build target ./chairlift-first-run > error.log 2>&1; then
  echo 'license notices accepted a dependency without a licence' >&2
  exit 1
fi
grep -Fx 'license notices: example.test/leaf v0.1.0: no license text at the module root' error.log
test ! -e target/THIRD_PARTY_NOTICES.txt

printf 'Fixture licence.\n' > leaf/COPYING
printf 'Fixture notice.\n' > leaf/NOTICE
printf 'Fixture asset licence.\n' > leaf/fonts/OFL.txt
python3 "$script" --after-build reversed ./chairlift-first-run
test ! -e reversed/THIRD_PARTY_NOTICES.txt
python3 "$script" --after-build reversed ./chairlift
grep -Fx 'Fixture licence.' reversed/THIRD_PARTY_NOTICES.txt
grep -Fx 'Fixture notice.' reversed/THIRD_PARTY_NOTICES.txt
grep -Fx 'Fixture asset licence.' reversed/THIRD_PARTY_NOTICES.txt
python3 "$script" combined.txt ./chairlift ./chairlift-first-run
cmp reversed/THIRD_PARTY_NOTICES.txt combined.txt
