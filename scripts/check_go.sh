#!/usr/bin/env bash
# Go 核心门禁（make check-go / make check-go-only）
#
#   bash scripts/check_go.sh            # 全部：gofmt → vet → test → 引擎层对拍 → Go 核心 macOS 构建 → ABI 校验
#   bash scripts/check_go.sh --no-rust  # 不依赖 Rust：需要 Rust 产物的对拍响亮 SKIP，全程不调用 cargo
#
# 没有 go 命令时整组 SKIP（退出码 0）；有 go 时任一步失败即退出非零。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

NO_RUST=0
if [[ "${1:-}" == "--no-rust" ]]; then
    NO_RUST=1
elif [[ $# -gt 0 ]]; then
    echo "用法: $0 [--no-rust]" >&2
    exit 2
fi
if [[ $NO_RUST -eq 0 ]] && ! command -v cargo >/dev/null 2>&1; then
    echo "SKIP go/rust 对拍：未找到 cargo，按 --no-rust 运行"
    NO_RUST=1
fi

if ! command -v go >/dev/null 2>&1; then
    echo "SKIP go: 未找到 go（Go 核心检查整组跳过；安装 Go ≥ 1.21 后启用）"
    exit 0
fi
echo "==> [go] $(go version)"

echo "==> [go 1/6] gofmt -l go/"
unformatted="$(gofmt -l go)"
if [[ -n "$unformatted" ]]; then
    echo "以下文件未 gofmt：" >&2
    echo "$unformatted" >&2
    exit 1
fi

echo "==> [go 2/6] go vet ./..."
go -C go vet ./...

echo "==> [go 3/6] go test ./..."
go -C go test ./...

echo "==> [go 4/6] 引擎层对拍（Rust 回放器 vs Go 回放器）"
if [[ $NO_RUST -eq 1 ]]; then
    echo "SKIP 引擎层对拍：需要 Rust 回放器（cargo）"
else
    python3 scripts/replay_compare.py
fi

is_mac=0
[[ "$(uname -s)" == "Darwin" ]] && is_mac=1

APP_DYLIB=""
echo "==> [go 5/6] Go 核心 macOS 宿主构建（HANGEWUBI_CORE=go build.sh local）"
if [[ $is_mac -eq 1 ]] && command -v swiftc >/dev/null 2>&1; then
    LOG="${TMPDIR:-/tmp}/hangewubi-host-macos-go.log"
    if ! HANGEWUBI_CORE=go bash platform/macos/build.sh local >"$LOG" 2>&1; then
        tail -20 "$LOG" >&2
        echo "FAIL host macos (go): build.sh local 失败（日志 ${LOG}）" >&2
        exit 1
    fi
    APP_DYLIB="$ROOT_DIR/target/macos-app-go/HangeWubi.app/Contents/MacOS/libhangewubi.dylib"
    codesign --verify --deep --strict "$ROOT_DIR/target/macos-app-go/HangeWubi.app"
    echo "OK   host macos (go): target/macos-app-go/HangeWubi.app"
else
    echo "SKIP host macos (go): 非 macOS 或缺 swiftc"
fi

echo "==> [go 6/6] ABI 一致性校验（scripts/check_go_abi.py）"
if [[ $is_mac -eq 1 ]] && command -v clang >/dev/null 2>&1; then
    abi_args=()
    [[ $NO_RUST -eq 1 ]] && abi_args+=(--no-rust)
    [[ -n "$APP_DYLIB" ]] && abi_args+=(--dylib "$APP_DYLIB")
    python3 scripts/check_go_abi.py ${abi_args[@]+"${abi_args[@]}"}
else
    echo "SKIP ABI 校验：非 macOS 或缺 clang"
fi

echo "==> [go] 全部通过"
