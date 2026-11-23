#!/bin/bash
# 把构建好的晗戈五笔装到本机（当前用户，不需要 sudo）
# 用法:
#   platform/macos/install.sh [HangeWubi.app 路径]
# 不给路径时按 target/macos-app-go/、target/macos-app/（及其 -wubi-only 版）的顺序取最近修改的那个。
# 步骤：结束正在运行的 HangeWubi → 替换 ~/Library/Input Methods/HangeWubi.app →
#       调 TISRegisterInputSource 注册并启用输入源（platform/macos/register_input_source.swift）。
# 可重复运行（幂等）；任一步出错即停止。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
APP_NAME="HangeWubi.app"
INSTALL_DIR="$HOME/Library/Input Methods"
DEST="$INSTALL_DIR/$APP_NAME"

if [[ $# -gt 1 ]]; then
    echo "用法: $0 [HangeWubi.app 路径]" >&2
    exit 2
fi

if [[ $# -eq 1 ]]; then
    SRC="${1%/}"
else
    SRC=""
    for dir in macos-app-go macos-app macos-app-go-wubi-only macos-app-wubi-only; do
        candidate="$PROJECT_ROOT/target/$dir/$APP_NAME"
        if [[ -d "$candidate" && ( -z "$SRC" || "$candidate" -nt "$SRC" ) ]]; then
            SRC="$candidate"
        fi
    done
    if [[ -z "$SRC" ]]; then
        echo "错误: target/ 下没有构建好的 ${APP_NAME}，请先运行: HANGEWUBI_CORE=go platform/macos/build.sh local" >&2
        exit 1
    fi
fi

if [[ ! -x "$SRC/Contents/MacOS/HangeWubi" || ! -f "$SRC/Contents/MacOS/libhangewubi.dylib" ]]; then
    echo "错误: $SRC 不是完整的 $APP_NAME" >&2
    exit 1
fi
codesign --verify --deep --strict "$SRC"

CORE=$(/usr/libexec/PlistBuddy -c "Print :HangeWubiCore" "$SRC/Contents/Info.plist" 2>/dev/null || echo rust)
echo "=== 安装晗戈五笔（核心: ${CORE}）==="
echo "  来源: $SRC"
echo "  目标: $DEST"

# 1. 结束正在运行的输入法进程（没有在运行也不算错）
# 按已安装路径匹配，避免误杀同名进程（如 iOS 模拟器里的 HangeWubi.app）
PROC_PATTERN="^$DEST/Contents/MacOS/HangeWubi"
if pgrep -f "$PROC_PATTERN" >/dev/null; then
    echo "[1/3] 结束正在运行的 HangeWubi ..."
    pkill -f "$PROC_PATTERN" || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        pgrep -f "$PROC_PATTERN" >/dev/null || break
        sleep 0.5
    done
    if pgrep -f "$PROC_PATTERN" >/dev/null; then
        echo "错误: HangeWubi 进程未能结束" >&2
        exit 1
    fi
else
    echo "[1/3] HangeWubi 未在运行"
fi

# 2. 替换安装（先拷到临时名再改名，避免拷贝中途失败留下半个 .app）
echo "[2/3] 拷贝到 $INSTALL_DIR ..."
mkdir -p "$INSTALL_DIR"
STAGING="$INSTALL_DIR/.$APP_NAME.installing"
rm -rf "$STAGING"
ditto "$SRC" "$STAGING"
rm -rf "$DEST"
mv "$STAGING" "$DEST"
codesign --verify --deep --strict "$DEST"

# 3. 注册并启用输入源
echo "[3/3] 注册输入源 ..."
swift "$SCRIPT_DIR/register_input_source.swift" "$DEST"

echo ""
echo "=== 安装完成 ==="
echo "下一步：点菜单栏的输入法菜单选择「晗戈五笔」。"
echo "若输入法菜单里没有出现晗戈五笔，请注销并重新登录，然后在 系统设置 › 键盘 › 输入法 中添加。"
