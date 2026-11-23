//! 晗戈五笔 · 确定性对拍回放器（Rust 侧参考实现）
//!
//! 逐行读取一个回放脚本，按顺序**直接调用 `hangewubi::ffi` 的 `extern "C"` 入口**
//! （与各宿主走完全相同的 C-ABI 路径），把每一步的返回值与引擎状态快照以规范文本
//! 打印到 stdout。Go 移植版的回放器（`go/cmd/replay`）必须对同一脚本输出**逐字节相同**
//! 的文本。本注释即「回放脚本格式与输出格式规范」，是 Go 侧实现的唯一依据。
//!
//! # 0. 运行约定
//!
//! - 用法：`replay <脚本路径>`（Rust：`cargo run --release --bin replay -- <脚本>`）。
//!   恰好 1 个参数，否则 stderr 报错、退出码 2。
//! - **工作目录必须是仓库根**。脚本里的数据文件路径（`init` 的码表路径、
//!   `load_user_dict` 的 fixture 路径）一律**原样**交给 FFI，即相对仓库根解析；
//!   回放器不做任何路径改写（`init` 幂等判定比较的是原样路径，改写会改变语义）。
//! - 每个进程只回放一个脚本（FFI 是进程级全局状态）。进程启动时引擎处于未初始化态。
//! - 回放器启动时在系统临时目录下新建一个本进程私有目录（目录名不进入输出），
//!   结束时删除。见 §3 的 `@saved` / `@missing` / `@bad`。
//! - 先完整解析整个脚本：任何一行非法（未知命令、参数个数不符、参数不合语法、
//!   文件非 UTF-8 等）→ 不执行任何步骤，stderr 报错，退出码 2，stdout 无输出。
//!   全部步骤执行完 → 退出码 0。对拍只比较退出码为 0 时的 stdout。
//!
//! # 1. 脚本词法
//!
//! - 文件必须是合法 UTF-8（不得带 BOM）。按 `\n` 切行；行尾若有一个 `\r` 先去掉。
//! - 去掉行首尾的空格（0x20）与制表符（0x09）后：空行忽略；以 `#` 开头的行是注释，忽略。
//!   只有整行注释，没有行内注释（命令行中间出现的 `#` 是普通字符）。
//! - 行内除制表符外不得出现其他控制字符（< 0x20 或 0x7f），否则为非法脚本。
//! - 有效行按「一个或多个空格 / 制表符」切分为 token。第 1 个 token 是命令名
//!   （大小写敏感，原样比较），其余为参数。
//! - 「行号」= 该行在文件中的 1 起序号（按 `\n` 计）；「步号」= 有效行（命令行）的 1 起序号。
//!
//! # 2. 参数 token 的取值语法
//!
//! 先看**原始 token 文本**（未反转义）是否为特殊记号，再做反转义：
//!
//! | 原始 token          | 含义                                        |
//! |---------------------|---------------------------------------------|
//! | `-`                 | 可空字符串参数（下表 `str?`）传 NULL 指针   |
//! | `@saved` `@missing` `@bad` | 仅 `save_user_dict` / `load_user_dict` 的路径参数，见 §3 |
//!
//! 反转义规则（作用于 `str` / `str?` / `byte` 类参数；结果是一串字节）：
//!
//! | 写法     | 字节                         |
//! |----------|------------------------------|
//! | `\\`     | `\`（0x5C）                  |
//! | `\s`     | 空格 0x20                    |
//! | `\t`     | 0x09                         |
//! | `\n`     | 0x0A                         |
//! | `\r`     | 0x0D                         |
//! | `\-`     | `-`（用于表达字面量 `-`，避免被当成 NULL） |
//! | `\e`     | 空（不产生字节；单独一个 `\e` 即空字符串） |
//! | `\xHH`   | 任意字节 0xHH（恰好 2 位十六进制，大小写均可；可产生非法 UTF-8） |
//!
//! 其余 `\` 组合（含 token 末尾孤立的 `\`）为非法脚本。非 `\` 字节原样保留
//! （脚本是 UTF-8，故汉字等直接写即可）。
//!
//! 参数类型：
//!
//! - `str`  ：反转义后的字节串。交给 C 时：若含 0x00，**截断到第一个 0x00 之前**
//!   （C 字符串的真实语义），再补结尾 NUL。
//! - `str?` ：同 `str`，但原始 token 为 `-` 时传 NULL。
//! - `byte` ：反转义后必须**恰好 1 个字节**，作为 `c_char` 按位传入（如 `a`、`\s`、
//!   `\x00`、`\x80`、`\\`）。
//! - `bool` ：原始 token 必须是 `0` 或 `1`。
//! - `u8`   ：原始 token 为 1 个以上十进制数字（不带符号，允许前导零），值 ∈ [0, 255]。
//! - `usize`：同上，值 ∈ [0, 2^64−1]（仅支持 64 位平台）。
//!
//! # 3. 命令表（与 `include/hangewubi.h` 一一对应；`ffi_free_*` 除外，由回放器内部调用）
//!
//! | 命令 | 参数 | 调用 | 返回类别 |
//! |------|------|------|----------|
//! | `init` | `str?` 码表路径 | `ffi_init` | int |
//! | `init_pinyin` | `str?` 码表, `str?` 拼音词典 | `ffi_init_with_pinyin` | int |
//! | `has_pinyin` | — | `ffi_has_pinyin` | bool |
//! | `key` | `byte` | `ffi_handle_key` | result |
//! | `space` | — | `ffi_handle_space` | result |
//! | `number` | `u8` | `ffi_handle_number` | result |
//! | `backspace` | — | `ffi_handle_backspace` | result |
//! | `escape` | — | `ffi_handle_escape` | result |
//! | `enter` | — | `ffi_handle_enter` | result |
//! | `punct` | `byte` | `ffi_handle_punctuation` | result |
//! | `semicolon` | — | `ffi_handle_semicolon` | result |
//! | `quote` | — | `ffi_handle_quote` | result |
//! | `next_page` | — | `ffi_next_page` | result |
//! | `prev_page` | — | `ffi_prev_page` | result |
//! | `toggle_mode` | — | `ffi_toggle_mode` | void |
//! | `toggle_chinese_punct` | — | `ffi_toggle_chinese_punct` | bool |
//! | `get_chinese_punct` | — | `ffi_get_chinese_punct` | bool |
//! | `set_chinese_punct` | `bool` | `ffi_set_chinese_punct` | void |
//! | `toggle_full_width` | — | `ffi_toggle_full_width` | bool |
//! | `get_full_width` | — | `ffi_get_full_width` | bool |
//! | `toggle_traditional` | — | `ffi_toggle_traditional` | bool |
//! | `set_traditional` | `bool` | `ffi_set_traditional` | void |
//! | `get_traditional` | — | `ffi_get_traditional` | bool |
//! | `take_beep` | — | `ffi_take_beep` | bool |
//! | `get_mode` | — | `ffi_get_mode` | int |
//! | `get_buffer` | — | `ffi_get_buffer` | string |
//! | `get_candidates` | — | `ffi_get_candidates` | list |
//! | `get_candidate_hint` | `usize` | `ffi_get_candidate_hint` | string |
//! | `set_code_hint` | `bool` | `ffi_set_code_hint` | void |
//! | `set_common_chars_only` | `bool` | `ffi_set_common_chars_only` | void |
//! | `set_auto_phrase` | `bool` | `ffi_set_auto_phrase` | void |
//! | `set_association` | `bool` | `ffi_set_association` | void |
//! | `is_associating` | — | `ffi_is_associating` | bool |
//! | `break_auto_phrase` | — | `ffi_break_auto_phrase` | void |
//! | `preview_word_code` | `str?` 词 | `ffi_preview_word_code` | string |
//! | `add_custom_word` | `str?` 词 | `ffi_add_custom_word` | int |
//! | `remove_custom_word` | `str?` 词, `str?` 编码 | `ffi_remove_custom_word` | bool |
//! | `list_custom_words` | — | `ffi_list_custom_words` | string |
//! | `set_config` | `bool` `bool` `u8` `u8` `u8` `bool` | `ffi_set_config`（参数顺序同 C 头） | void |
//! | `add_user_word` | `str?` 编码, `str?` 文本 | `ffi_add_user_word` | void |
//! | `save_user_dict` | 可省略的 1 个路径参数 | `ffi_save_user_dict` | save |
//! | `load_user_dict` | 1 个路径参数 | `ffi_load_user_dict` | bool |
//!
//! 参数个数必须严格相符（`save_user_dict` 为 0 或 1 个）。
//!
//! 用户词典路径参数（原始 token）：
//!
//! - `save_user_dict` 省略参数或 `@saved`：私有目录下的 `user_dict.json`；
//!   `-`：NULL；`@bad`：私有目录下**不存在的子目录**里的文件（写入必失败）；
//!   其他任何 token 均为非法脚本（禁止写仓库内文件）。
//! - `load_user_dict`：`@saved` 同上（从未成功 save 过则文件不存在 → 空词典）；
//!   `-`：NULL；`@missing`：私有目录下一个不存在的文件；`@bad` 同 save；
//!   其他 token 按 `str` 反转义后作为相对仓库根的路径原样传入（如 fixture）。
//!
//! # 4. 输出格式
//!
//! 输出为 UTF-8 文本，每行以单个 `\n` 结尾（任何平台都不输出 `\r`），无行尾空格。
//! 每一步依次输出：步头、返回值行（1 行或多行）、状态快照。
//!
//! ## 4.1 字符串字面量 `Q(s)`
//!
//! FFI 返回的 `char*` 打印为 `NULL`（空指针）或带双引号的字面量 `"..."`
//! （空串即 `""`）。引号内逐字节转义：
//!
//! - `\` → `\\`，`"` → `\"`，0x0A → `\n`，0x09 → `\t`，0x0D → `\r`；
//! - 其余 < 0x20 的字节与 0x7F → `\xHH`（**小写**两位十六进制）；
//! - 不构成合法 UTF-8 的字节逐个 → `\xHH`（小写）；
//! - 其余（可打印 ASCII 与合法 UTF-8 多字节字符）原样输出。
//!
//! ## 4.2 步头
//!
//! `#<步号> L<行号> <命令行>`，其中 `<命令行>` = 该行原始 token（**不反转义**）以单个空格连接。
//! 例：`#3 L7 key a`。
//!
//! ## 4.3 返回值行（每行以两个空格缩进）
//!
//! - int（`int64_t` / `int32_t` / `uint8_t`）：`  ret <十进制>`，负数带 `-`，例 `  ret -1`。
//! - bool：`  ret true` / `  ret false`。
//! - void：`  ret void`。
//! - string：`  ret NULL` 或 `  ret "<Q>"`；随后回放器调用 `ffi_free_string`。
//! - result（`FfiResult`）：`  ret <ACTION> <TEXT>`，ACTION ∈ `COMMIT`
//!   `UPDATE_CANDIDATES` `RESET` `UNHANDLED`（C 枚举名去掉 `FFI_ACTION_` 前缀）；
//!   TEXT 为 `NULL` 或 `"<Q>"`。随后对 text 调用 `ffi_free_string`。
//! - list（`get_candidates`）：先 `  ret list <count>`，再对 i = 0..count−1 各一行
//!   `  ret.<i> "<text>" code="<code>" user=<true|false>`（text/code 若为空指针则写 `NULL`
//!   而非带引号字面量）；随后 `ffi_free_candidate_list`。
//! - save：先 `  ret true|false`。若为 true，读取刚写出的文件，按 §4.5 规范化后逐行输出
//!   `  file | <行>`（行内容原样输出、不转义不加引号——规范化 JSON 必为合法 UTF-8 且不含
//!   控制字符）。为 false 时不输出文件。文件无法读取或解析时输出一行 `  file | <unparseable>`。
//!
//! ## 4.4 状态快照（每步之后，含查询类命令之后）
//!
//! 依次调用以下**无副作用**的入口（注意：快照**不调用** `ffi_take_beep`，
//! 因其有清除副作用；提示音标志只在脚本显式 `take_beep` 时读取）：
//! `ffi_get_mode`、`ffi_get_buffer`、`ffi_is_associating`、`ffi_has_pinyin`、
//! `ffi_get_chinese_punct`、`ffi_get_full_width`、`ffi_get_traditional`、
//! `ffi_get_candidates`，以及对 i = 0..count−1 的 `ffi_get_candidate_hint(i)`。输出：
//!
//! ```text
//!   state mode=<u8> buffer=<NULL|"Q"> assoc=<bool> pinyin=<bool> cpunct=<bool> fullw=<bool> trad=<bool>
//!   cand.<i> "<text>" code="<code>" user=<bool> hint=<NULL|"Q">
//! ```
//!
//! `cand.<i>` 行每个当前页候选一行（0 个候选则没有这些行）；text/code 为空指针时写 `NULL`。
//! 未初始化引擎时各入口返回其安全默认值，照常打印（如 `buffer=NULL`）。
//!
//! ## 4.5 用户词典文件规范化（save）
//!
//! Rust 的 `UserDict` 内部是 `HashMap<String, Vec<UserEntry>>`，`serde_json` 写出的
//! `entries` 对象成员顺序依赖进程级随机哈希种子，**跨进程不确定**
//! （`src/user_dict.rs:22`）。因此不打印原始文件，而是：把文件解析为
//! `{"entries": {编码: [条目...]}}`，按**编码字符串的 UTF-8 字节序升序**重排 `entries`
//! 的成员（每个编码下的条目数组保持文件中的原顺序），再以 `serde_json::to_string_pretty`
//! 格式重新输出。该格式的确切规则（Go 侧必须自行实现同样的编码器，勿直接用
//! `encoding/json`，见下）：
//!
//! - 两空格缩进；对象成员写作 `"key": value`（冒号后一个空格），成员间 `,` 后换行；
//!   空对象写 `{}`，空数组写 `[]`（不换行）；文件末尾无换行（规范化文本按 `\n` 切行后逐行输出）。
//! - 顶层只有一个成员 `entries`。每个条目对象的成员顺序固定为
//!   `code`、`text`、`weight`、`use_count`，且仅当 `custom` 为 true 时追加 `"custom": true`
//!   （false 时省略该成员）。`weight` / `use_count` 为无符号十进制整数。
//! - 字符串转义（serde_json 规则）：`"` → `\"`，`\` → `\\`，0x08 → `\b`，0x0C → `\f`，
//!   0x0A → `\n`，0x0D → `\r`，0x09 → `\t`，其余 < 0x20 → `\u00XX`（**小写**十六进制）；
//!   0x7F、`<` `>` `&`、U+2028/U+2029 及所有非 ASCII 字符**原样**输出（不转义）。
//!
//! 示例（`add_user_word xy 自造` 后 `save_user_dict`）：
//!
//! ```text
//!   ret true
//!   file | {
//!   file |   "entries": {
//!   file |     "xy": [
//!   file |       {
//!   file |         "code": "xy",
//!   file |         "text": "自造",
//!   file |         "weight": 500,
//!   file |         "use_count": 0
//!   file |       }
//!   file |     ]
//!   file |   }
//!   file | }
//! ```
//!
//! ## 4.6 完整示例
//!
//! ```text
//! #1 L1 init_pinyin data/wubi86.txt data/pinyin.txt
//!   ret 89273
//!   state mode=0 buffer="" assoc=false pinyin=true cpunct=true fullw=false trad=false
//! #2 L2 key a
//!   ret UPDATE_CANDIDATES NULL
//!   state mode=0 buffer="a" assoc=false pinyin=true cpunct=true fullw=false trad=false
//!   cand.0 "工" code="a" user=false hint=NULL
//!   ...
//! ```

use std::collections::BTreeMap;
use std::ffi::{CStr, CString, c_char};
use std::io::{self, BufWriter, Write};
use std::path::{Path, PathBuf};

use hangewubi::ffi::{self, FfiAction, FfiCandidate, FfiResult};
use hangewubi::user_dict::UserEntry;
use serde::{Deserialize, Serialize};

/// 可空字符串参数：None = NULL 指针
type OptBytes = Option<Vec<u8>>;

/// 用户词典路径参数
enum DictPath {
    /// 私有目录下的 user_dict.json
    Saved,
    /// 私有目录下不存在的文件
    Missing,
    /// 私有目录下不存在的子目录里的文件
    Bad,
    /// NULL 指针
    Null,
    /// 相对仓库根的路径（仅 load）
    Literal(Vec<u8>),
}

/// 一条回放操作（与 hangewubi.h 导出入口一一对应）
enum Op {
    Init(OptBytes),
    InitPinyin(OptBytes, OptBytes),
    HasPinyin,
    Key(u8),
    Space,
    Number(u8),
    Backspace,
    Escape,
    Enter,
    Punct(u8),
    Semicolon,
    Quote,
    NextPage,
    PrevPage,
    ToggleMode,
    ToggleChinesePunct,
    GetChinesePunct,
    SetChinesePunct(bool),
    ToggleFullWidth,
    GetFullWidth,
    ToggleTraditional,
    SetTraditional(bool),
    GetTraditional,
    TakeBeep,
    GetMode,
    GetBuffer,
    GetCandidates,
    GetCandidateHint(usize),
    SetCodeHint(bool),
    SetCommonCharsOnly(bool),
    SetAutoPhrase(bool),
    SetAssociation(bool),
    IsAssociating,
    BreakAutoPhrase,
    PreviewWordCode(OptBytes),
    AddCustomWord(OptBytes),
    RemoveCustomWord(OptBytes, OptBytes),
    ListCustomWords,
    SetConfig(bool, bool, u8, u8, u8, bool),
    AddUserWord(OptBytes, OptBytes),
    SaveUserDict(DictPath),
    LoadUserDict(DictPath),
}

/// 一个已解析的脚本步骤
struct Step {
    line_no: usize,
    echo: String,
    op: Op,
}

// ==================== 脚本解析 ====================

/// 按 §2 反转义一个 token
fn unescape(raw: &str) -> Result<Vec<u8>, String> {
    let bytes = raw.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if b != b'\\' {
            out.push(b);
            i += 1;
            continue;
        }
        let Some(&next) = bytes.get(i + 1) else {
            return Err(format!("token 末尾孤立的反斜杠: {raw}"));
        };
        match next {
            b'\\' => out.push(b'\\'),
            b's' => out.push(b' '),
            b't' => out.push(b'\t'),
            b'n' => out.push(b'\n'),
            b'r' => out.push(b'\r'),
            b'-' => out.push(b'-'),
            b'e' => {}
            b'x' => {
                let hex = bytes
                    .get(i + 2..i + 4)
                    .and_then(|h| std::str::from_utf8(h).ok())
                    .filter(|h| h.bytes().all(|c| c.is_ascii_hexdigit()))
                    .ok_or_else(|| format!("\\x 后需恰好 2 位十六进制: {raw}"))?;
                out.push(u8::from_str_radix(hex, 16).map_err(|e| e.to_string())?);
                i += 4;
                continue;
            }
            _ => return Err(format!("未知转义 \\{}: {raw}", next as char)),
        }
        i += 2;
    }
    Ok(out)
}

fn parse_opt_str(raw: &str) -> Result<OptBytes, String> {
    if raw == "-" {
        Ok(None)
    } else {
        unescape(raw).map(Some)
    }
}

fn parse_byte(raw: &str) -> Result<u8, String> {
    match unescape(raw)?.as_slice() {
        [b] => Ok(*b),
        _ => Err(format!("byte 参数须恰好 1 个字节: {raw}")),
    }
}

fn parse_bool(raw: &str) -> Result<bool, String> {
    match raw {
        "0" => Ok(false),
        "1" => Ok(true),
        _ => Err(format!("bool 参数须为 0 或 1: {raw}")),
    }
}

fn parse_uint<T: std::str::FromStr>(raw: &str) -> Result<T, String> {
    if raw.is_empty() || !raw.bytes().all(|c| c.is_ascii_digit()) {
        return Err(format!("整数参数须为十进制数字: {raw}"));
    }
    raw.parse::<T>().map_err(|_| format!("整数参数越界: {raw}"))
}

fn parse_save_path(raw: &str) -> Result<DictPath, String> {
    match raw {
        "@saved" => Ok(DictPath::Saved),
        "@bad" => Ok(DictPath::Bad),
        "-" => Ok(DictPath::Null),
        _ => Err(format!("save_user_dict 只接受 @saved/@bad/-: {raw}")),
    }
}

fn parse_load_path(raw: &str) -> Result<DictPath, String> {
    match raw {
        "@saved" => Ok(DictPath::Saved),
        "@missing" => Ok(DictPath::Missing),
        "@bad" => Ok(DictPath::Bad),
        "-" => Ok(DictPath::Null),
        _ => unescape(raw).map(DictPath::Literal),
    }
}

/// 解析一行命令（已切好 token）
fn parse_op(cmd: &str, args: &[&str]) -> Result<Op, String> {
    let arity = |n: usize| -> Result<(), String> {
        if args.len() == n {
            Ok(())
        } else {
            Err(format!("{cmd} 需要 {n} 个参数，实际 {}", args.len()))
        }
    };
    let no_arg = |op: Op| arity(0).map(|_| op);
    let one_bool = |f: fn(bool) -> Op| -> Result<Op, String> {
        arity(1)?;
        Ok(f(parse_bool(args[0])?))
    };
    match cmd {
        "init" => {
            arity(1)?;
            Ok(Op::Init(parse_opt_str(args[0])?))
        }
        "init_pinyin" => {
            arity(2)?;
            Ok(Op::InitPinyin(
                parse_opt_str(args[0])?,
                parse_opt_str(args[1])?,
            ))
        }
        "has_pinyin" => no_arg(Op::HasPinyin),
        "key" => {
            arity(1)?;
            Ok(Op::Key(parse_byte(args[0])?))
        }
        "space" => no_arg(Op::Space),
        "number" => {
            arity(1)?;
            Ok(Op::Number(parse_uint(args[0])?))
        }
        "backspace" => no_arg(Op::Backspace),
        "escape" => no_arg(Op::Escape),
        "enter" => no_arg(Op::Enter),
        "punct" => {
            arity(1)?;
            Ok(Op::Punct(parse_byte(args[0])?))
        }
        "semicolon" => no_arg(Op::Semicolon),
        "quote" => no_arg(Op::Quote),
        "next_page" => no_arg(Op::NextPage),
        "prev_page" => no_arg(Op::PrevPage),
        "toggle_mode" => no_arg(Op::ToggleMode),
        "toggle_chinese_punct" => no_arg(Op::ToggleChinesePunct),
        "get_chinese_punct" => no_arg(Op::GetChinesePunct),
        "set_chinese_punct" => one_bool(Op::SetChinesePunct),
        "toggle_full_width" => no_arg(Op::ToggleFullWidth),
        "get_full_width" => no_arg(Op::GetFullWidth),
        "toggle_traditional" => no_arg(Op::ToggleTraditional),
        "set_traditional" => one_bool(Op::SetTraditional),
        "get_traditional" => no_arg(Op::GetTraditional),
        "take_beep" => no_arg(Op::TakeBeep),
        "get_mode" => no_arg(Op::GetMode),
        "get_buffer" => no_arg(Op::GetBuffer),
        "get_candidates" => no_arg(Op::GetCandidates),
        "get_candidate_hint" => {
            arity(1)?;
            Ok(Op::GetCandidateHint(parse_uint(args[0])?))
        }
        "set_code_hint" => one_bool(Op::SetCodeHint),
        "set_common_chars_only" => one_bool(Op::SetCommonCharsOnly),
        "set_auto_phrase" => one_bool(Op::SetAutoPhrase),
        "set_association" => one_bool(Op::SetAssociation),
        "is_associating" => no_arg(Op::IsAssociating),
        "break_auto_phrase" => no_arg(Op::BreakAutoPhrase),
        "preview_word_code" => {
            arity(1)?;
            Ok(Op::PreviewWordCode(parse_opt_str(args[0])?))
        }
        "add_custom_word" => {
            arity(1)?;
            Ok(Op::AddCustomWord(parse_opt_str(args[0])?))
        }
        "remove_custom_word" => {
            arity(2)?;
            Ok(Op::RemoveCustomWord(
                parse_opt_str(args[0])?,
                parse_opt_str(args[1])?,
            ))
        }
        "list_custom_words" => no_arg(Op::ListCustomWords),
        "set_config" => {
            arity(6)?;
            Ok(Op::SetConfig(
                parse_bool(args[0])?,
                parse_bool(args[1])?,
                parse_uint(args[2])?,
                parse_uint(args[3])?,
                parse_uint(args[4])?,
                parse_bool(args[5])?,
            ))
        }
        "add_user_word" => {
            arity(2)?;
            Ok(Op::AddUserWord(
                parse_opt_str(args[0])?,
                parse_opt_str(args[1])?,
            ))
        }
        "save_user_dict" => match args {
            [] => Ok(Op::SaveUserDict(DictPath::Saved)),
            [p] => Ok(Op::SaveUserDict(parse_save_path(p)?)),
            _ => Err(format!(
                "save_user_dict 需要 0 或 1 个参数，实际 {}",
                args.len()
            )),
        },
        "load_user_dict" => {
            arity(1)?;
            Ok(Op::LoadUserDict(parse_load_path(args[0])?))
        }
        _ => Err(format!("未知命令: {cmd}")),
    }
}

/// 解析整个脚本；任何一行非法即整体失败
fn parse_script(content: &[u8]) -> Result<Vec<Step>, String> {
    let text = std::str::from_utf8(content).map_err(|e| format!("脚本不是合法 UTF-8: {e}"))?;
    let mut steps = Vec::new();
    for (idx, raw_line) in text.split('\n').enumerate() {
        let line_no = idx + 1;
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let line = line.trim_matches([' ', '\t']);
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        if line.bytes().any(|b| b != b'\t' && (b < 0x20 || b == 0x7f)) {
            return Err(format!("第 {line_no} 行含控制字符"));
        }
        let tokens: Vec<&str> = line.split([' ', '\t']).filter(|t| !t.is_empty()).collect();
        let op = parse_op(tokens[0], &tokens[1..]).map_err(|e| format!("第 {line_no} 行: {e}"))?;
        steps.push(Step {
            line_no,
            echo: tokens.join(" "),
            op,
        });
    }
    Ok(steps)
}

// ==================== 输出 ====================

/// §4.1 引号内转义（不含外层引号）
fn escape_bytes(bytes: &[u8]) -> String {
    let mut out = String::with_capacity(bytes.len());
    let mut rest = bytes;
    while !rest.is_empty() {
        let (valid, invalid_len) = match std::str::from_utf8(rest) {
            Ok(s) => (s, 0),
            Err(e) => {
                let valid = std::str::from_utf8(&rest[..e.valid_up_to()]).unwrap_or_default();
                (valid, e.error_len().unwrap_or(rest.len() - e.valid_up_to()))
            }
        };
        for ch in valid.chars() {
            match ch {
                '\\' => out.push_str("\\\\"),
                '"' => out.push_str("\\\""),
                '\n' => out.push_str("\\n"),
                '\t' => out.push_str("\\t"),
                '\r' => out.push_str("\\r"),
                c if (c as u32) < 0x20 || c as u32 == 0x7f => {
                    out.push_str(&format!("\\x{:02x}", c as u32));
                }
                c => out.push(c),
            }
        }
        let start = valid.len();
        for &b in &rest[start..start + invalid_len] {
            out.push_str(&format!("\\x{b:02x}"));
        }
        rest = &rest[start + invalid_len..];
    }
    out
}

/// 打印 C 字符串：NULL 或 "..."（不释放）
fn fmt_cstr(p: *const c_char) -> String {
    if p.is_null() {
        "NULL".to_string()
    } else {
        let bytes = unsafe { CStr::from_ptr(p) }.to_bytes();
        format!("\"{}\"", escape_bytes(bytes))
    }
}

/// 打印并释放 FFI 返回的字符串
fn take_cstr(p: *mut c_char) -> String {
    let s = fmt_cstr(p);
    unsafe { ffi::ffi_free_string(p) };
    s
}

fn fmt_result(r: FfiResult) -> String {
    let action = match r.action {
        FfiAction::Commit => "COMMIT",
        FfiAction::UpdateCandidates => "UPDATE_CANDIDATES",
        FfiAction::Reset => "RESET",
        FfiAction::Unhandled => "UNHANDLED",
    };
    format!("{action} {}", take_cstr(r.text))
}

/// 取当前页候选的 (text, code, is_user) 文本形式，并释放列表
fn take_candidates() -> Vec<(String, String, bool)> {
    let list = ffi::ffi_get_candidates();
    let items: &[FfiCandidate] = if list.candidates.is_null() || list.count == 0 {
        &[]
    } else {
        unsafe { std::slice::from_raw_parts(list.candidates, list.count) }
    };
    let out = items
        .iter()
        .map(|c| (fmt_cstr(c.text), fmt_cstr(c.code), c.is_user))
        .collect();
    ffi::ffi_free_candidate_list(list);
    out
}

/// 转成 C 字符串：截断到第一个 NUL
fn to_cstring(bytes: &[u8]) -> CString {
    let end = bytes.iter().position(|&b| b == 0).unwrap_or(bytes.len());
    CString::new(&bytes[..end]).unwrap_or_default()
}

fn opt_cstring(arg: &OptBytes) -> Option<CString> {
    arg.as_deref().map(to_cstring)
}

fn ptr_of(c: &Option<CString>) -> *const c_char {
    c.as_ref().map_or(std::ptr::null(), |c| c.as_ptr())
}

/// 用户词典文件规范化（§4.5）
#[derive(Serialize, Deserialize)]
struct CanonDict {
    entries: BTreeMap<String, Vec<UserEntry>>,
}

fn canonical_dict(path: &Path) -> String {
    std::fs::read_to_string(path)
        .ok()
        .and_then(|s| serde_json::from_str::<CanonDict>(&s).ok())
        .and_then(|d| serde_json::to_string_pretty(&d).ok())
        .unwrap_or_else(|| "<unparseable>".to_string())
}

// ==================== 执行 ====================

struct Replayer {
    saved: PathBuf,
    missing: PathBuf,
    bad: PathBuf,
    out: Vec<String>,
}

impl Replayer {
    fn dict_path(&self, p: &DictPath) -> Option<CString> {
        let path = match p {
            DictPath::Saved => &self.saved,
            DictPath::Missing => &self.missing,
            DictPath::Bad => &self.bad,
            DictPath::Null => return None,
            DictPath::Literal(bytes) => return Some(to_cstring(bytes)),
        };
        Some(to_cstring(path.to_string_lossy().as_bytes()))
    }

    fn ret(&mut self, s: impl std::fmt::Display) {
        self.out.push(format!("  ret {s}"));
    }

    fn run(&mut self, op: &Op) {
        match op {
            Op::Init(p) => {
                let c = opt_cstring(p);
                let r = unsafe { ffi::ffi_init(ptr_of(&c)) };
                self.ret(r);
            }
            Op::InitPinyin(p, py) => {
                let (c, cp) = (opt_cstring(p), opt_cstring(py));
                let r = unsafe { ffi::ffi_init_with_pinyin(ptr_of(&c), ptr_of(&cp)) };
                self.ret(r);
            }
            Op::HasPinyin => self.ret(ffi::ffi_has_pinyin()),
            Op::Key(b) => self.ret(fmt_result(ffi::ffi_handle_key(*b as c_char))),
            Op::Space => self.ret(fmt_result(ffi::ffi_handle_space())),
            Op::Number(n) => self.ret(fmt_result(ffi::ffi_handle_number(*n))),
            Op::Backspace => self.ret(fmt_result(ffi::ffi_handle_backspace())),
            Op::Escape => self.ret(fmt_result(ffi::ffi_handle_escape())),
            Op::Enter => self.ret(fmt_result(ffi::ffi_handle_enter())),
            Op::Punct(b) => self.ret(fmt_result(ffi::ffi_handle_punctuation(*b as c_char))),
            Op::Semicolon => self.ret(fmt_result(ffi::ffi_handle_semicolon())),
            Op::Quote => self.ret(fmt_result(ffi::ffi_handle_quote())),
            Op::NextPage => self.ret(fmt_result(ffi::ffi_next_page())),
            Op::PrevPage => self.ret(fmt_result(ffi::ffi_prev_page())),
            Op::ToggleMode => {
                ffi::ffi_toggle_mode();
                self.ret("void");
            }
            Op::ToggleChinesePunct => self.ret(ffi::ffi_toggle_chinese_punct()),
            Op::GetChinesePunct => self.ret(ffi::ffi_get_chinese_punct()),
            Op::SetChinesePunct(v) => {
                ffi::ffi_set_chinese_punct(*v);
                self.ret("void");
            }
            Op::ToggleFullWidth => self.ret(ffi::ffi_toggle_full_width()),
            Op::GetFullWidth => self.ret(ffi::ffi_get_full_width()),
            Op::ToggleTraditional => self.ret(ffi::ffi_toggle_traditional()),
            Op::SetTraditional(v) => {
                ffi::ffi_set_traditional(*v);
                self.ret("void");
            }
            Op::GetTraditional => self.ret(ffi::ffi_get_traditional()),
            Op::TakeBeep => self.ret(ffi::ffi_take_beep()),
            Op::GetMode => self.ret(ffi::ffi_get_mode()),
            Op::GetBuffer => self.ret(take_cstr(ffi::ffi_get_buffer())),
            Op::GetCandidates => {
                let list = take_candidates();
                self.ret(format!("list {}", list.len()));
                for (i, (text, code, user)) in list.iter().enumerate() {
                    self.out
                        .push(format!("  ret.{i} {text} code={code} user={user}"));
                }
            }
            Op::GetCandidateHint(i) => self.ret(take_cstr(ffi::ffi_get_candidate_hint(*i))),
            Op::SetCodeHint(v) => {
                ffi::ffi_set_code_hint(*v);
                self.ret("void");
            }
            Op::SetCommonCharsOnly(v) => {
                ffi::ffi_set_common_chars_only(*v);
                self.ret("void");
            }
            Op::SetAutoPhrase(v) => {
                ffi::ffi_set_auto_phrase(*v);
                self.ret("void");
            }
            Op::SetAssociation(v) => {
                ffi::ffi_set_association(*v);
                self.ret("void");
            }
            Op::IsAssociating => self.ret(ffi::ffi_is_associating()),
            Op::BreakAutoPhrase => {
                ffi::ffi_break_auto_phrase();
                self.ret("void");
            }
            Op::PreviewWordCode(w) => {
                let c = opt_cstring(w);
                let r = unsafe { ffi::ffi_preview_word_code(ptr_of(&c)) };
                self.ret(take_cstr(r));
            }
            Op::AddCustomWord(w) => {
                let c = opt_cstring(w);
                let r = unsafe { ffi::ffi_add_custom_word(ptr_of(&c)) };
                self.ret(r);
            }
            Op::RemoveCustomWord(w, code) => {
                let (cw, cc) = (opt_cstring(w), opt_cstring(code));
                let r = unsafe { ffi::ffi_remove_custom_word(ptr_of(&cw), ptr_of(&cc)) };
                self.ret(r);
            }
            Op::ListCustomWords => self.ret(take_cstr(ffi::ffi_list_custom_words())),
            Op::SetConfig(a, b, enter, empty, count, pinyin) => {
                ffi::ffi_set_config(*a, *b, *enter, *empty, *count, *pinyin);
                self.ret("void");
            }
            Op::AddUserWord(code, text) => {
                let (cc, ct) = (opt_cstring(code), opt_cstring(text));
                unsafe { ffi::ffi_add_user_word(ptr_of(&cc), ptr_of(&ct)) };
                self.ret("void");
            }
            Op::SaveUserDict(p) => {
                let c = self.dict_path(p);
                let ok = unsafe { ffi::ffi_save_user_dict(ptr_of(&c)) };
                self.ret(ok);
                if ok {
                    let path = c
                        .as_ref()
                        .map(|c| PathBuf::from(c.to_string_lossy().as_ref()))
                        .unwrap_or_default();
                    for line in canonical_dict(&path).split('\n') {
                        self.out.push(format!("  file | {line}"));
                    }
                }
            }
            Op::LoadUserDict(p) => {
                let c = self.dict_path(p);
                let r = unsafe { ffi::ffi_load_user_dict(ptr_of(&c)) };
                self.ret(r);
            }
        }
    }

    /// §4.4 状态快照（不调用 take_beep）
    fn snapshot(&mut self) {
        let mode = ffi::ffi_get_mode();
        let buffer = take_cstr(ffi::ffi_get_buffer());
        let assoc = ffi::ffi_is_associating();
        let pinyin = ffi::ffi_has_pinyin();
        let cpunct = ffi::ffi_get_chinese_punct();
        let fullw = ffi::ffi_get_full_width();
        let trad = ffi::ffi_get_traditional();
        self.out.push(format!(
            "  state mode={mode} buffer={buffer} assoc={assoc} pinyin={pinyin} \
             cpunct={cpunct} fullw={fullw} trad={trad}"
        ));
        let list = take_candidates();
        for (i, (text, code, user)) in list.iter().enumerate() {
            let hint = take_cstr(ffi::ffi_get_candidate_hint(i));
            self.out.push(format!(
                "  cand.{i} {text} code={code} user={user} hint={hint}"
            ));
        }
    }
}

/// 进程私有临时目录（结束时删除）
fn make_private_dir() -> io::Result<PathBuf> {
    let nanos = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or_default();
    let dir = std::env::temp_dir().join(format!("hangewubi-replay-{}-{nanos}", std::process::id()));
    std::fs::create_dir_all(&dir)?;
    Ok(dir)
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    if args.len() != 2 {
        eprintln!("用法: replay <脚本路径>（工作目录须为仓库根）");
        std::process::exit(2);
    }
    let steps = match std::fs::read(&args[1])
        .map_err(|e| format!("读取脚本失败 {}: {e}", args[1]))
        .and_then(|c| parse_script(&c))
    {
        Ok(s) => s,
        Err(e) => {
            eprintln!("非法脚本 {}: {e}", args[1]);
            std::process::exit(2);
        }
    };
    let dir = match make_private_dir() {
        Ok(d) => d,
        Err(e) => {
            eprintln!("创建私有临时目录失败: {e}");
            std::process::exit(2);
        }
    };

    let mut replayer = Replayer {
        saved: dir.join("user_dict.json"),
        missing: dir.join("missing.json"),
        bad: dir.join("no_such_dir").join("user_dict.json"),
        out: Vec::new(),
    };
    let stdout = io::stdout();
    let mut w = BufWriter::new(stdout.lock());
    let mut io_ok = true;
    for (n, step) in steps.iter().enumerate() {
        replayer
            .out
            .push(format!("#{} L{} {}", n + 1, step.line_no, step.echo));
        replayer.run(&step.op);
        replayer.snapshot();
        for line in replayer.out.drain(..) {
            io_ok &= writeln!(w, "{line}").is_ok();
        }
    }
    io_ok &= w.flush().is_ok();
    let _ = std::fs::remove_dir_all(&dir);
    if !io_ok {
        std::process::exit(1);
    }
}
