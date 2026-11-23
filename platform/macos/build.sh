#!/bin/bash
# 构建晗戈五笔 macOS 输入法
# 用法:
#   ./build.sh          — 开发模式（ad-hoc 签名）
#   ./build.sh dev      — 同上
#   ./build.sh release  — Developer ID 签名 + 强化运行时
#   ./build.sh dist     — Developer ID 签名 + 公证 + DMG 打包
#   ./build.sh local    — 本机自用：与 release 相同的编译选项（不定义 DEBUG、无 /tmp 日志）+ ad-hoc 签名，
#                         不需要开发者证书、不公证；装到本机用 platform/macos/install.sh
#   HANGEWUBI_EDITION=wubi-only ./build.sh [模式] — 纯五笔版（不含拼音数据，z 为万能键）；
#                       默认 standard 标准版。纯五笔版输出到 target/macos-app-wubi-only/
#   HANGEWUBI_CORE=go ./build.sh [模式] — 用 go/ 下的 Go 核心构建 libhangewubi.dylib（全程不调用
#                       cargo/rustc，只需 Go ≥ 1.21 + Swift + clang）；默认 rust。Go 核心输出到
#                       target/macos-app-go/（纯五笔版 target/macos-app-go-wubi-only/）
set -e

# ==================== 基本变量 ====================

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
EDITION="${HANGEWUBI_EDITION:-standard}"
CORE="${HANGEWUBI_CORE:-rust}"
BUILD_DIR="$PROJECT_ROOT/target/macos-app"
DMG_SUFFIX=""
if [[ "$CORE" == "go" ]]; then
    BUILD_DIR="$PROJECT_ROOT/target/macos-app-go"
    DMG_SUFFIX="-go"
fi
if [[ "$EDITION" == "wubi-only" ]]; then
    BUILD_DIR="$BUILD_DIR-wubi-only"
    DMG_SUFFIX="$DMG_SUFFIX-wubi-only"
fi
# 核心动态库所在目录：Rust 为 cargo 的 target/release；Go 为 target/go（与 Rust 产物互不覆盖）
CORE_LIB_DIR="$PROJECT_ROOT/target/release"
if [[ "$CORE" == "go" ]]; then
    CORE_LIB_DIR="$PROJECT_ROOT/target/go"
fi
# 与 Swift 壳的 -target arm64-apple-macos14.0 一致
MACOS_MIN="14.0"
APP_NAME="HangeWubi.app"
BUILD_MODE="${1:-dev}"

# 签名相关常量
SIGNING_IDENTITY="Developer ID Application: Han Lin (7H7QT6A3TG)"
TEAM_ID="7H7QT6A3TG"
APPLE_ID="gin.linhan@gmail.com"
ENTITLEMENTS="$SCRIPT_DIR/entitlements.plist"

# 从 Cargo.toml 读取版本号
VERSION=$(grep '^version' "$PROJECT_ROOT/Cargo.toml" | head -1 | sed 's/.*"\(.*\)".*/\1/')

# ==================== 凭据加载 ====================

load_credentials() {
    # 优先从 ~/.apple-developer/config 读取
    if [ -f "$HOME/.apple-developer/config" ]; then
        echo "  从 ~/.apple-developer/config 加载凭据"
        source "$HOME/.apple-developer/config"
    fi

    # 回退到项目根目录的 .env
    if [ -z "$APPLE_APP_SPECIFIC_PASSWORD" ] && [ -f "$PROJECT_ROOT/.env" ]; then
        echo "  从 .env 加载凭据"
        source "$PROJECT_ROOT/.env"
    fi

    # 回退到 Keychain
    if [ -z "$APPLE_APP_SPECIFIC_PASSWORD" ]; then
        APPLE_APP_SPECIFIC_PASSWORD=$(security find-generic-password -s "hangewubi-notarize" -w 2>/dev/null || true)
        if [ -n "$APPLE_APP_SPECIFIC_PASSWORD" ]; then
            echo "  从 Keychain 加载凭据"
        fi
    fi
}

# ==================== 参数校验 ====================

if [[ "$BUILD_MODE" != "dev" && "$BUILD_MODE" != "release" && "$BUILD_MODE" != "dist" && "$BUILD_MODE" != "local" ]]; then
    echo "错误: 未知的构建模式 '$BUILD_MODE'"
    echo "用法: $0 [dev|release|dist|local]"
    exit 1
fi

if [[ "$EDITION" != "standard" && "$EDITION" != "wubi-only" ]]; then
    echo "错误: 未知的版本类型 HANGEWUBI_EDITION='$EDITION'"
    echo "可选: standard（默认，含拼音数据）| wubi-only（纯五笔版）"
    exit 1
fi

if [[ "$CORE" != "rust" && "$CORE" != "go" ]]; then
    echo "错误: 未知的核心 HANGEWUBI_CORE='$CORE'"
    echo "可选: rust（默认）| go（go/ 下的 Go 核心，不需要 Rust 工具链）"
    exit 1
fi

if [[ "$CORE" == "go" ]]; then
    echo "=== 构建晗戈五笔 macOS 输入法 (v${VERSION}, 模式: ${BUILD_MODE}, 版本类型: ${EDITION}, 核心: go) ==="
else
    echo "=== 构建晗戈五笔 macOS 输入法 (v${VERSION}, 模式: ${BUILD_MODE}, 版本类型: ${EDITION}) ==="
fi

# release 和 dist 模式需要加载凭据
if [[ "$BUILD_MODE" == "release" || "$BUILD_MODE" == "dist" ]]; then
    load_credentials
fi

# dist 模式必须有 App-Specific Password
if [[ "$BUILD_MODE" == "dist" && -z "$APPLE_APP_SPECIFIC_PASSWORD" ]]; then
    echo ""
    echo "错误: dist 模式需要 APPLE_APP_SPECIFIC_PASSWORD 用于公证。"
    echo "请通过以下任一方式配置:"
    echo "  1. 在 ~/.apple-developer/config 中设置 APPLE_APP_SPECIFIC_PASSWORD=xxx"
    echo "  2. 添加 Keychain 项: security add-generic-password -s 'hangewubi-notarize' -a '$APPLE_ID' -w 'your-password'"
    echo "  3. 在项目根目录 .env 中设置 APPLE_APP_SPECIFIC_PASSWORD=xxx"
    exit 1
fi

# ==================== 1. 编译核心引擎 ====================

cd "$PROJECT_ROOT"
if [[ "$CORE" == "go" ]]; then
    echo "[1/6] 编译 Go 引擎..."
    if ! command -v go >/dev/null 2>&1; then
        echo "错误: HANGEWUBI_CORE=go 需要 Go ≥ 1.21（https://go.dev/dl/），未找到 go 命令"
        exit 1
    fi
    mkdir -p "$CORE_LIB_DIR"
    MACOSX_DEPLOYMENT_TARGET="$MACOS_MIN" \
    CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
    CGO_CFLAGS="-O2 -mmacosx-version-min=$MACOS_MIN" \
    CGO_LDFLAGS="-mmacosx-version-min=$MACOS_MIN" \
        go -C "$PROJECT_ROOT/go" build -buildmode=c-shared -trimpath -ldflags="-s -w" \
        -o "$CORE_LIB_DIR/libhangewubi.dylib" ./cabi
    # c-shared 会顺带生成 cgo 版头文件；宿主只用 include/hangewubi.h，删掉以免误用
    rm -f "$CORE_LIB_DIR/libhangewubi.h"
else
    echo "[1/6] 编译 Rust 引擎..."
    cargo build --release
fi

# ==================== 2. 创建 .app bundle 结构 ====================

echo "[2/6] 创建 .app bundle..."
rm -rf "$BUILD_DIR/$APP_NAME"
mkdir -p "$BUILD_DIR/$APP_NAME/Contents/MacOS"
mkdir -p "$BUILD_DIR/$APP_NAME/Contents/Resources/data"

cp "$SCRIPT_DIR/Info.plist" "$BUILD_DIR/$APP_NAME/Contents/"
# Go 核心构建标记：「关于」页版本文字据此追加「· Go 核心」；Rust 构建不写该键
if [[ "$CORE" == "go" ]]; then
    /usr/libexec/PlistBuddy -c "Add :HangeWubiCore string go" "$BUILD_DIR/$APP_NAME/Contents/Info.plist"
fi

# ==================== 3. 编译 Swift 壳 ====================

echo "[3/6] 编译 Swift 壳..."
# dev 模式定义 DEBUG（启用 /tmp 文件日志）；release/dist 不定义，关闭热路径写盘
SWIFT_MODE_FLAGS=""
if [[ "$BUILD_MODE" == "dev" ]]; then
    SWIFT_MODE_FLAGS="-DDEBUG"
fi
swiftc \
    $SWIFT_MODE_FLAGS \
    -target arm64-apple-macos14.0 \
    -import-objc-header "$SCRIPT_DIR/BridgingHeader.h" \
    -L "$CORE_LIB_DIR" \
    -lhangewubi \
    -framework InputMethodKit \
    -framework Cocoa \
    -o "$BUILD_DIR/$APP_NAME/Contents/MacOS/HangeWubi" \
    "$SCRIPT_DIR/main.swift" \
    "$SCRIPT_DIR/InputController.swift"

# ==================== 4. 复制资源文件 ====================

echo "[4/6] 复制资源..."
cp "$CORE_LIB_DIR/libhangewubi.dylib" "$BUILD_DIR/$APP_NAME/Contents/MacOS/"
cp "$PROJECT_ROOT/data/wubi86.txt" "$BUILD_DIR/$APP_NAME/Contents/Resources/data/"
# 纯五笔版不带拼音数据：引擎找不到拼音文件时静默走纯五笔
if [[ "$EDITION" == "standard" ]]; then
    cp "$PROJECT_ROOT/data/pinyin.txt" "$BUILD_DIR/$APP_NAME/Contents/Resources/data/"
fi
cp "$PROJECT_ROOT/data/config.toml" "$BUILD_DIR/$APP_NAME/Contents/Resources/data/"

# 复制应用图标
cp "$SCRIPT_DIR/AppIcon.icns" "$BUILD_DIR/$APP_NAME/Contents/Resources/AppIcon.icns"

# 复制本地化文件
cp -r "$SCRIPT_DIR/zh-Hans.lproj" "$BUILD_DIR/$APP_NAME/Contents/Resources/"
cp -r "$SCRIPT_DIR/en.lproj" "$BUILD_DIR/$APP_NAME/Contents/Resources/"

# ==================== 5. 生成菜单栏图标 ====================

echo "[5/6] 生成菜单栏图标..."
ICON_PATH="$BUILD_DIR/$APP_NAME/Contents/Resources/icon.png"
swift -e '
import AppKit
let size = NSSize(width: 16, height: 16)
let img = NSImage(size: size)
img.lockFocus()
let attrs: [NSAttributedString.Key: Any] = [
    .font: NSFont.systemFont(ofSize: 13),
    .foregroundColor: NSColor.black
]
"晗".draw(at: NSPoint(x: 1, y: 0), withAttributes: attrs)
img.unlockFocus()
let tiff = img.tiffRepresentation!
let rep = NSBitmapImageRep(data: tiff)!
let png = rep.representation(using: .png, properties: [:])!
try! png.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
' "$ICON_PATH"

# 修复 dylib 路径（查找实际引用路径并替换为 @executable_path）
OLD_DYLIB_PATH=$(otool -L "$BUILD_DIR/$APP_NAME/Contents/MacOS/HangeWubi" | grep libhangewubi | awk '{print $1}')
if [ -n "$OLD_DYLIB_PATH" ]; then
    install_name_tool -change "$OLD_DYLIB_PATH" "@executable_path/libhangewubi.dylib" \
        "$BUILD_DIR/$APP_NAME/Contents/MacOS/HangeWubi"
fi

# ==================== 6. 代码签名 ====================

echo "[6/6] 代码签名..."

if [[ "$BUILD_MODE" == "dev" || "$BUILD_MODE" == "local" ]]; then
    # 开发 / 本机模式: ad-hoc 签名（不需要证书；不启用强化运行时，免得库校验拒载 ad-hoc 签名的 dylib）
    echo "  使用 ad-hoc 签名（${BUILD_MODE} 模式）"
    codesign --force --sign - "$BUILD_DIR/$APP_NAME/Contents/MacOS/libhangewubi.dylib"
    codesign --force --deep --sign - "$BUILD_DIR/$APP_NAME"
else
    # release / dist 模式: Developer ID 签名 + 强化运行时
    echo "  使用 Developer ID 签名 + 强化运行时"

    # 先签 dylib
    codesign --force --sign "$SIGNING_IDENTITY" \
        --options runtime \
        --timestamp \
        --entitlements "$ENTITLEMENTS" \
        "$BUILD_DIR/$APP_NAME/Contents/MacOS/libhangewubi.dylib"

    # 再签整个 .app（--deep 会递归签名所有内嵌的可执行文件和框架）
    codesign --force --deep --sign "$SIGNING_IDENTITY" \
        --options runtime \
        --timestamp \
        --entitlements "$ENTITLEMENTS" \
        "$BUILD_DIR/$APP_NAME"

    # 验证签名
    echo "  验证签名..."
    codesign --verify --verbose=2 "$BUILD_DIR/$APP_NAME"
    echo "  签名验证通过"
fi

# ==================== 7. DMG 打包 + 公证（仅 dist 模式） ====================

if [[ "$BUILD_MODE" == "dist" ]]; then
    DMG_NAME="HangeWubi-${VERSION}${DMG_SUFFIX}.dmg"
    DMG_PATH="$BUILD_DIR/$DMG_NAME"

    echo ""
    echo "=== 创建 DMG 安装包 ==="

    # 创建 DMG（带自定义卷图标）
    echo "[DMG] 打包 $DMG_NAME ..."
    rm -f "$DMG_PATH"

    # 创建临时暂存目录，放入 app 和卷图标
    STAGING_DIR="$BUILD_DIR/dmg-staging"
    rm -rf "$STAGING_DIR"
    mkdir -p "$STAGING_DIR"
    cp -R "$BUILD_DIR/$APP_NAME" "$STAGING_DIR/"
    cp "$SCRIPT_DIR/AppIcon.icns" "$STAGING_DIR/.VolumeIcon.icns"
    SetFile -a C "$STAGING_DIR"

    hdiutil create -volname "HangeWubi" \
        -srcfolder "$STAGING_DIR" \
        -ov -format UDZO \
        "$DMG_PATH"

    # 清理暂存目录
    rm -rf "$STAGING_DIR"

    # 签名 DMG（Gatekeeper 会在挂载前检查 DMG 签名）
    echo "[DMG] 签名 $DMG_NAME ..."
    codesign --force --sign "$SIGNING_IDENTITY" \
        --timestamp \
        "$DMG_PATH"
    echo "[DMG] 验证 DMG 签名..."
    codesign --verify --verbose=2 "$DMG_PATH"

    echo ""
    echo "=== 公证 DMG ==="

    # 提交公证
    echo "[公证] 提交 $DMG_NAME 到 Apple 公证服务..."
    xcrun notarytool submit "$DMG_PATH" \
        --apple-id "$APPLE_ID" \
        --team-id "$TEAM_ID" \
        --password "$APPLE_APP_SPECIFIC_PASSWORD" \
        --wait

    # 装订公证票据
    echo "[公证] 装订公证票据..."
    xcrun stapler staple "$DMG_PATH"

    echo ""
    echo "=== 公证完成 ==="
    echo "DMG 输出: $DMG_PATH"
fi

# ==================== 完成 ====================

echo ""
echo "=== 构建完成 (v${VERSION}, 模式: ${BUILD_MODE}, 版本类型: ${EDITION}) ==="
echo "App 输出: $BUILD_DIR/$APP_NAME"

if [[ "$BUILD_MODE" == "dev" ]]; then
    echo ""
    echo "安装方法:"
    echo "  cp -r $BUILD_DIR/$APP_NAME ~/Library/Input\\ Methods/"
    echo "  然后注销重新登录，在系统设置 > 键盘 > 输入源中添加"
fi
if [[ "$BUILD_MODE" == "local" ]]; then
    echo ""
    echo "安装到本机: platform/macos/install.sh \"$BUILD_DIR/$APP_NAME\""
fi
