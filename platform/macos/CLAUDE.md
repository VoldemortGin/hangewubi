# CLAUDE.md — macOS 宿主

**这是 macOS 宿主。** 语言 Swift，框架 InputMethodKit（IMKit），系统输入法。

## 关键文件
- `main.swift` — 入口，注册 `IMKServer`、菜单栏图标。
- `InputController.swift` — `IMKInputController` 子类，接键盘事件、调 C 契约、把候选/提交交回系统。
- `BridgingHeader.h` — 引入唯一 C 头 `include/hangewubi.h`（`#import` 仓库根的头）。
- `Info.plist` / `entitlements.plist` / `*.lproj` / `AppIcon.icns` — bundle 元数据、签名授权、本地化、图标。
- `build.sh` — 构建 `.app`（`dev` ad-hoc / `release` Developer ID / `dist` 公证+DMG / `local` 本机自用 ad-hoc）。
- `install.sh` + `register_input_source.swift` — 把构建好的 `.app` 装到 `~/Library/Input Methods/` 并注册、启用输入源（不需要 sudo，可重复运行）。

## 薄宿主纪律
只做 IMKit 集成、菜单/UI、把 `FfiResult` / `FfiCandidateList` 转成 IMKit 习惯用法。**不得**在 Swift 里实现任何编码 / 拆字 / 候选 / 配置逻辑——那只属于核心 `src/`（及其 Go 移植 `go/`）。

## 如何消费核心
经 `BridgingHeader.h` → `include/hangewubi.h`（**生成产物，禁止手改**；改契约去核心 `src/ffi.rs`）。链接 **`libhangewubi.dylib`**（cdylib），`build.sh` 用 `-lhangewubi -L target/release`（Go 核心为 `-L target/go`）链接，并 `install_name_tool` 改成 `@executable_path/`。FFI 返回的字符串/列表记得调 `ffi_free_*` 释放。

## 如何构建
```
./platform/macos/build.sh        # dev：编译核心 + Swift 壳 + 打包 .app + ad-hoc 签名
./platform/macos/build.sh dist   # Developer ID 签名 + 公证 + DMG
./platform/macos/build.sh local  # 本机自用：release 同款编译选项 + ad-hoc 签名，不需要证书、不公证
HANGEWUBI_CORE=go ./platform/macos/build.sh local   # 用 go/ 的 Go 核心（不需要 Rust）→ target/macos-app-go/
./platform/macos/install.sh [HangeWubi.app]          # 装到本机并注册输入源
```

- `HANGEWUBI_CORE`：`rust`（默认）| `go`。`go` 时用 `go build -buildmode=c-shared` 构建 `target/go/libhangewubi.dylib`，全程不调用 cargo / rustc / cbindgen（直接用已提交的 `include/hangewubi.h`），并在 Info.plist 写 `HangeWubiCore=go`（「关于」页显示「· Go 核心」）。
- 输出目录：`target/macos-app[-go][-wubi-only]/`，核心 × 版本类型（`HANGEWUBI_EDITION`）组合互不覆盖。
- `local` 与 `dev` 都是 ad-hoc 签名、无强化运行时；区别是 `dev` 定义 `DEBUG`（热路径写 `/tmp` 日志），`local` 不定义。

> 跨语言约束与全局路由见根 `/CLAUDE.md`。
