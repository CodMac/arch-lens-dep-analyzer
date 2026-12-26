#!/usr/bin/env bash
# 检查 x/cpp/test 下是否重新出现内联 C/C++ 源码用例。
# 约定：分析类用例的源码必须放在 x/cpp/testdata/<layer>/<case>/，
# 测试通过 testsupport.ReadBytes / ResolveTree / Run*Dir 读取，不得硬编码在 *_test.go。
set -euo pipefail

root="${1:-x/cpp/test}"

patterns=(
  'const src = `'
  'src := `'
  'src := \[\]byte\(`'
  'src := \[\]byte\("'
  'writeFixture\(t, dir,'
  'WriteSourceToTemp\(t,'
)

fail=0
for pattern in "${patterns[@]}"; do
  hits="$(grep -rnE "$pattern" "$root" --include='*_test.go' || true)"
  if [ -n "$hits" ]; then
    echo "检测到内联 C/C++ 用例源码（请移入 x/cpp/testdata/）："
    echo "$hits"
    fail=1
  fi
done

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "cpp test fixtures: ok"
