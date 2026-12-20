#!/bin/sh
# 离线 ARMv7 面板复验：交叉编译真实 GOARCH=arm/GOARM=7 测试二进制，
# 在无网络的 QEMU（或 arm/v7 容器）中执行 scripts/dev/verify 在 Linux 上才跑的
# TestPanel / TestRouter 集合。用于 #173/#174/#161 的「ARMv7 TestPanel」验收项。
# 不访问真实路由器/订阅/SSH，不下发 netfilter 规则。
set -eu
cd "$(dirname "$0")/../.."
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0

OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
RC=0
SUMMARY=""

build() { # $1=tags $2=outname
  GOOS=linux GOARCH=arm GOARM=7 go test -c -tags="$1" -o "$OUT/$2.test" ./cmd/routepanel
  # 必须是真实 32 位 ARM ELF，否则视为未交叉编译成功
  if ! file "$OUT/$2.test" | grep -q 'ELF 32-bit.*ARM'; then
    echo "ARMV7_BUILD_FAIL: $2 不是 ARMv7 ELF" >&2
    RC=1
  fi
}

run_arm() { # $1=outname $2=test.run 正则
  local bin="$OUT/$1.test"
  local pattern="$2"
  local log="$OUT/$1.log"
  if command -v qemu-arm-static >/dev/null 2>&1; then
    qemu-arm-static "$bin" -test.count=1 -test.run "$pattern" -test.v >"$log" 2>&1
  elif command -v docker >/dev/null 2>&1; then
    docker run --rm --platform linux/arm/v7 --network none -v "$OUT:/work:ro" \
      debian:bookworm-slim "/work/$1.test" -test.count=1 -test.run "$pattern" -test.v >"$log" 2>&1
  else
    echo "ARMV7_RUNNER_MISSING: 需要 qemu-arm-static 或 docker --platform linux/arm/v7" >&2
    return 1
  fi
}

echo "=== 交叉编译 ARMv7 面板测试二进制 ==="
build "routepanel_center" "panel_center" || RC=1
build "routepanel_center,routepanel_router" "panel_both" || RC=1
echo "  $(file "$OUT/panel_center.test" 2>/dev/null | sed 's/.*: //')"
echo "  $(file "$OUT/panel_both.test" 2>/dev/null | sed 's/.*: //')"

echo "=== 离线执行 ARMv7 TestPanel（routepanel_center） ==="
if run_arm "panel_center" '^TestPanel'; then
  tail -6 "$OUT/panel_center.log"
  N=$(grep -c '^--- PASS:' "$OUT/panel_center.log" || true)
  if grep -q '^PASS$' "$OUT/panel_center.log" && [ "$N" -gt 0 ] && ! grep -q '^--- FAIL:' "$OUT/panel_center.log"; then
    echo "ARMV7_CENTER_RESULT=PASS ($N tests)"
    SUMMARY="$SUMMARY- routepanel_center: $N 项 TestPanel 通过（离线 ARMv7）\n"
  else
    echo "ARMV7_CENTER_RESULT=FAIL" >&2; RC=1
  fi
else
  cat "$OUT/panel_center.log" 2>/dev/null | tail -20 >&2
  echo "ARMV7_CENTER_RESULT=FAIL" >&2; RC=1
fi

echo "=== 离线执行 ARMv7 TestPanel+TestRouter（center+router） ==="
if run_arm "panel_both" '^(TestPanel|TestRouter)'; then
  tail -6 "$OUT/panel_both.log"
  N=$(grep -c '^--- PASS:' "$OUT/panel_both.log" || true)
  if grep -q '^PASS$' "$OUT/panel_both.log" && [ "$N" -gt 0 ] && ! grep -q '^--- FAIL:' "$OUT/panel_both.log"; then
    echo "ARMV7_BOTH_RESULT=PASS ($N tests)"
    SUMMARY="$SUMMARY- routepanel_center,routepanel_router: $N 项 TestPanel/TestRouter 通过（离线 ARMv7）\n"
  else
    echo "ARMV7_BOTH_RESULT=FAIL" >&2; RC=1
  fi
else
  cat "$OUT/panel_both.log" 2>/dev/null | tail -20 >&2
  echo "ARMV7_BOTH_RESULT=FAIL" >&2; RC=1
fi

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "## ARMv7 面板离线复验"
    printf "%b" "$SUMMARY"
    echo ""
    echo "交叉编译 GOOS=linux GOARCH=arm GOARM=7，测试执行环境无网络；"
    echo "合成 controller/provider 响应，不访问真实路由器/订阅/SSH。"
  } >>"$GITHUB_STEP_SUMMARY"
fi

echo "=== 验证结束（退出码 ${RC}；0=ARMv7 面板测试全部通过）==="
[ "$RC" -eq 0 ]
