/*
 * 晗戈五笔 · ABI 级回放驱动（C 移植，对应 src/bin/replay.rs）
 *
 * 通过 dlopen 加载命令行指定的动态库，只经 include/hangewubi.h 声明的 C 接口回放脚本。
 * 对同一脚本，stdout 必须与 `target/release/replay <脚本>` 逐字节相同。
 * 脚本格式与输出格式规范见 src/bin/replay.rs 顶部注释。
 *
 * 用法：replay_abi [--repeat N] [--quiet] [--bench] <动态库路径> <脚本路径>
 *   --repeat N  整个脚本顺序执行 N 次（同进程、状态延续），只在第 1 遍输出
 *   --quiet     所有遍都不输出 stdout
 *   --bench     结束时向 stderr 打印一行计时与内存统计
 *               （rss_kb 取 TASK_VM_INFO 的 phys_footprint；malloc_kb 为 malloc 各 zone 在用字节，
 *               已扣除驱动自身的计时样本数组——FFI 返回给宿主的字符串 / 列表都在 malloc 堆上，
 *               循环多遍时它不增长即说明没有随步数增长的泄漏）
 * 退出码：0 成功；1 写 stdout 失败；2 参数 / 脚本错误；3 动态库加载或符号缺失。
 *
 * 编译：clang -std=c11 -O2 -Wall -Wextra -Werror -Iinclude tests/abi/replay_abi.c -o replay_abi
 */
#define _DARWIN_C_SOURCE
#define _GNU_SOURCE

#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <inttypes.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#ifdef __APPLE__
#include <malloc/malloc.h>
#include <mach/mach.h>
#endif

#include "hangewubi.h"

/* ==================== 函数指针表（类型全部来自头文件） ==================== */

#define FFI_FUNCS              \
    X(ffi_init)                \
    X(ffi_init_with_pinyin)    \
    X(ffi_has_pinyin)          \
    X(ffi_handle_key)          \
    X(ffi_handle_space)        \
    X(ffi_handle_number)       \
    X(ffi_handle_backspace)    \
    X(ffi_handle_escape)       \
    X(ffi_handle_enter)        \
    X(ffi_handle_punctuation)  \
    X(ffi_handle_semicolon)    \
    X(ffi_handle_quote)        \
    X(ffi_next_page)           \
    X(ffi_prev_page)           \
    X(ffi_toggle_mode)         \
    X(ffi_toggle_chinese_punct) \
    X(ffi_get_chinese_punct)   \
    X(ffi_set_chinese_punct)   \
    X(ffi_toggle_full_width)   \
    X(ffi_get_full_width)      \
    X(ffi_toggle_traditional)  \
    X(ffi_set_traditional)     \
    X(ffi_get_traditional)     \
    X(ffi_take_beep)           \
    X(ffi_get_mode)            \
    X(ffi_get_buffer)          \
    X(ffi_get_candidates)      \
    X(ffi_get_candidate_hint)  \
    X(ffi_set_code_hint)       \
    X(ffi_set_common_chars_only) \
    X(ffi_set_auto_phrase)     \
    X(ffi_set_association)     \
    X(ffi_is_associating)      \
    X(ffi_break_auto_phrase)   \
    X(ffi_preview_word_code)   \
    X(ffi_add_custom_word)     \
    X(ffi_remove_custom_word)  \
    X(ffi_list_custom_words)   \
    X(ffi_free_string)         \
    X(ffi_free_candidate_list) \
    X(ffi_set_config)          \
    X(ffi_add_user_word)       \
    X(ffi_save_user_dict)      \
    X(ffi_load_user_dict)

#define X(name) static __typeof__(name) *p_##name;
FFI_FUNCS
#undef X

#define F(name) (p_##name)

static bool load_library(const char *path) {
    void *h = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!h) {
        fprintf(stderr, "dlopen 失败 %s: %s\n", path, dlerror());
        return false;
    }
    bool ok = true;
#define X(name)                                                \
    p_##name = (__typeof__(name) *)dlsym(h, #name);            \
    if (!p_##name) {                                           \
        fprintf(stderr, "动态库缺少符号: %s\n", #name);        \
        ok = false;                                            \
    }
    FFI_FUNCS
#undef X
    return ok;
}

/* ==================== 通用工具 ==================== */

static void *xrealloc(void *p, size_t n) {
    void *q = realloc(p, n ? n : 1);
    if (!q) {
        fprintf(stderr, "内存不足\n");
        exit(2);
    }
    return q;
}

typedef struct {
    char *p;
    size_t len, cap;
} Buf;

static void buf_reserve(Buf *b, size_t extra) {
    if (b->len + extra + 1 > b->cap) {
        size_t cap = b->cap ? b->cap : 64;
        while (cap < b->len + extra + 1) cap *= 2;
        b->p = xrealloc(b->p, cap);
        b->cap = cap;
    }
}

static void buf_put(Buf *b, const void *s, size_t n) {
    buf_reserve(b, n);
    memcpy(b->p + b->len, s, n);
    b->len += n;
    b->p[b->len] = '\0';
}

static void buf_puts(Buf *b, const char *s) { buf_put(b, s, strlen(s)); }

static void buf_putc(Buf *b, char c) { buf_put(b, &c, 1); }

__attribute__((format(printf, 2, 3))) static void buf_printf(Buf *b, const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    char tmp[256];
    int n = vsnprintf(tmp, sizeof tmp, fmt, ap);
    va_end(ap);
    if (n < 0) return;
    if ((size_t)n < sizeof tmp) {
        buf_put(b, tmp, (size_t)n);
        return;
    }
    buf_reserve(b, (size_t)n);
    va_start(ap, fmt);
    vsnprintf(b->p + b->len, (size_t)n + 1, fmt, ap);
    va_end(ap);
    b->len += (size_t)n;
}

static void buf_free(Buf *b) {
    free(b->p);
    b->p = NULL;
    b->len = b->cap = 0;
}

static char *xstrndup(const char *s, size_t n) {
    char *p = xrealloc(NULL, n + 1);
    memcpy(p, s, n);
    p[n] = '\0';
    return p;
}

/* 严格 UTF-8（与 Rust str::from_utf8 相同）：返回 s 处合法字符的字节数，非法返回 0 */
static size_t utf8_char_len(const unsigned char *s, size_t n) {
    unsigned char c = s[0];
    if (c < 0x80) return 1;
    size_t len;
    unsigned char lo = 0x80, hi = 0xBF;
    if (c >= 0xC2 && c <= 0xDF) {
        len = 2;
    } else if (c >= 0xE0 && c <= 0xEF) {
        len = 3;
        if (c == 0xE0) lo = 0xA0;
        if (c == 0xED) hi = 0x9F;
    } else if (c >= 0xF0 && c <= 0xF4) {
        len = 4;
        if (c == 0xF0) lo = 0x90;
        if (c == 0xF4) hi = 0x8F;
    } else {
        return 0;
    }
    if (n < len) return 0;
    if (s[1] < lo || s[1] > hi) return 0;
    for (size_t i = 2; i < len; i++) {
        if (s[i] < 0x80 || s[i] > 0xBF) return 0;
    }
    return len;
}

static bool utf8_valid(const unsigned char *s, size_t n) {
    size_t i = 0;
    while (i < n) {
        size_t l = utf8_char_len(s + i, n - i);
        if (!l) return false;
        i += l;
    }
    return true;
}

static uint64_t now_ns(void) {
    struct timespec ts;
#ifdef CLOCK_MONOTONIC_RAW
    clock_gettime(CLOCK_MONOTONIC_RAW, &ts);
#else
    clock_gettime(CLOCK_MONOTONIC, &ts);
#endif
    return (uint64_t)ts.tv_sec * 1000000000u + (uint64_t)ts.tv_nsec;
}

/* ==================== 脚本解析（§1 §2 §3） ==================== */

typedef enum {
    OP_INIT,
    OP_INIT_PINYIN,
    OP_HAS_PINYIN,
    OP_KEY,
    OP_SPACE,
    OP_NUMBER,
    OP_BACKSPACE,
    OP_ESCAPE,
    OP_ENTER,
    OP_PUNCT,
    OP_SEMICOLON,
    OP_QUOTE,
    OP_NEXT_PAGE,
    OP_PREV_PAGE,
    OP_TOGGLE_MODE,
    OP_TOGGLE_CHINESE_PUNCT,
    OP_GET_CHINESE_PUNCT,
    OP_SET_CHINESE_PUNCT,
    OP_TOGGLE_FULL_WIDTH,
    OP_GET_FULL_WIDTH,
    OP_TOGGLE_TRADITIONAL,
    OP_SET_TRADITIONAL,
    OP_GET_TRADITIONAL,
    OP_TAKE_BEEP,
    OP_GET_MODE,
    OP_GET_BUFFER,
    OP_GET_CANDIDATES,
    OP_GET_CANDIDATE_HINT,
    OP_SET_CODE_HINT,
    OP_SET_COMMON_CHARS_ONLY,
    OP_SET_AUTO_PHRASE,
    OP_SET_ASSOCIATION,
    OP_IS_ASSOCIATING,
    OP_BREAK_AUTO_PHRASE,
    OP_PREVIEW_WORD_CODE,
    OP_ADD_CUSTOM_WORD,
    OP_REMOVE_CUSTOM_WORD,
    OP_LIST_CUSTOM_WORDS,
    OP_SET_CONFIG,
    OP_ADD_USER_WORD,
    OP_SAVE_USER_DICT,
    OP_LOAD_USER_DICT,
} OpKind;

/* 参数签名：S=str?  B=byte  8=u8  Z=usize  b=bool；V=save 路径（0/1 个）  L=load 路径 */
static const struct {
    const char *name;
    OpKind op;
    const char *sig;
} OPS[] = {
    {"init", OP_INIT, "S"},
    {"init_pinyin", OP_INIT_PINYIN, "SS"},
    {"has_pinyin", OP_HAS_PINYIN, ""},
    {"key", OP_KEY, "B"},
    {"space", OP_SPACE, ""},
    {"number", OP_NUMBER, "8"},
    {"backspace", OP_BACKSPACE, ""},
    {"escape", OP_ESCAPE, ""},
    {"enter", OP_ENTER, ""},
    {"punct", OP_PUNCT, "B"},
    {"semicolon", OP_SEMICOLON, ""},
    {"quote", OP_QUOTE, ""},
    {"next_page", OP_NEXT_PAGE, ""},
    {"prev_page", OP_PREV_PAGE, ""},
    {"toggle_mode", OP_TOGGLE_MODE, ""},
    {"toggle_chinese_punct", OP_TOGGLE_CHINESE_PUNCT, ""},
    {"get_chinese_punct", OP_GET_CHINESE_PUNCT, ""},
    {"set_chinese_punct", OP_SET_CHINESE_PUNCT, "b"},
    {"toggle_full_width", OP_TOGGLE_FULL_WIDTH, ""},
    {"get_full_width", OP_GET_FULL_WIDTH, ""},
    {"toggle_traditional", OP_TOGGLE_TRADITIONAL, ""},
    {"set_traditional", OP_SET_TRADITIONAL, "b"},
    {"get_traditional", OP_GET_TRADITIONAL, ""},
    {"take_beep", OP_TAKE_BEEP, ""},
    {"get_mode", OP_GET_MODE, ""},
    {"get_buffer", OP_GET_BUFFER, ""},
    {"get_candidates", OP_GET_CANDIDATES, ""},
    {"get_candidate_hint", OP_GET_CANDIDATE_HINT, "Z"},
    {"set_code_hint", OP_SET_CODE_HINT, "b"},
    {"set_common_chars_only", OP_SET_COMMON_CHARS_ONLY, "b"},
    {"set_auto_phrase", OP_SET_AUTO_PHRASE, "b"},
    {"set_association", OP_SET_ASSOCIATION, "b"},
    {"is_associating", OP_IS_ASSOCIATING, ""},
    {"break_auto_phrase", OP_BREAK_AUTO_PHRASE, ""},
    {"preview_word_code", OP_PREVIEW_WORD_CODE, "S"},
    {"add_custom_word", OP_ADD_CUSTOM_WORD, "S"},
    {"remove_custom_word", OP_REMOVE_CUSTOM_WORD, "SS"},
    {"list_custom_words", OP_LIST_CUSTOM_WORDS, ""},
    {"set_config", OP_SET_CONFIG, "bb888b"},
    {"add_user_word", OP_ADD_USER_WORD, "SS"},
    {"save_user_dict", OP_SAVE_USER_DICT, "V"},
    {"load_user_dict", OP_LOAD_USER_DICT, "L"},
};

typedef enum { DP_SAVED, DP_MISSING, DP_BAD, DP_NULL, DP_LITERAL } DictKind;

typedef struct {
    size_t line_no;
    char *echo;
    OpKind op;
    char *s[2];     /* str? 参数：NULL = 空指针；否则为截断到首个 NUL 的 C 字符串 */
    uint64_t u[6];  /* byte / u8 / usize / bool 参数（按参数位置） */
    DictKind dk;
    char *lit;      /* DP_LITERAL 的路径 */
} Step;

typedef struct {
    Step *v;
    size_t n, cap;
} Steps;

static void steps_free(Steps *ss) {
    for (size_t i = 0; i < ss->n; i++) {
        free(ss->v[i].echo);
        free(ss->v[i].s[0]);
        free(ss->v[i].s[1]);
        free(ss->v[i].lit);
    }
    free(ss->v);
    ss->v = NULL;
    ss->n = ss->cap = 0;
}

static int hexval(int c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

/* §2 反转义；成功返回 true，结果写入 out */
static bool unescape(const char *raw, Buf *out) {
    out->len = 0;
    buf_reserve(out, 0);
    out->p[0] = '\0';
    size_t n = strlen(raw);
    for (size_t i = 0; i < n;) {
        char b = raw[i];
        if (b != '\\') {
            buf_putc(out, b);
            i++;
            continue;
        }
        if (i + 1 >= n) return false;
        switch (raw[i + 1]) {
        case '\\': buf_putc(out, '\\'); break;
        case 's': buf_putc(out, ' '); break;
        case 't': buf_putc(out, '\t'); break;
        case 'n': buf_putc(out, '\n'); break;
        case 'r': buf_putc(out, '\r'); break;
        case '-': buf_putc(out, '-'); break;
        case 'e': break;
        case 'x': {
            if (i + 4 > n) return false;
            int h = hexval((unsigned char)raw[i + 2]);
            int l = hexval((unsigned char)raw[i + 3]);
            if (h < 0 || l < 0) return false;
            buf_putc(out, (char)(h * 16 + l));
            i += 4;
            continue;
        }
        default: return false;
        }
        i += 2;
    }
    return true;
}

/* 截断到首个 NUL 的 C 字符串副本 */
static char *to_cstring(const Buf *b) { return xstrndup(b->p, strlen(b->p)); }

static bool parse_opt_str(const char *raw, char **out) {
    if (strcmp(raw, "-") == 0) {
        *out = NULL;
        return true;
    }
    Buf b = {0};
    bool ok = unescape(raw, &b);
    if (ok) *out = to_cstring(&b);
    buf_free(&b);
    return ok;
}

static bool parse_uint(const char *raw, uint64_t max, uint64_t *out) {
    if (!*raw) return false;
    uint64_t v = 0;
    for (const char *p = raw; *p; p++) {
        if (*p < '0' || *p > '9') return false;
        uint64_t d = (uint64_t)(*p - '0');
        if (v > (max - d) / 10) return false;
        v = v * 10 + d;
    }
    *out = v;
    return true;
}

static bool parse_arg(char sig, const char *raw, Step *st, size_t i) {
    switch (sig) {
    case 'S': return parse_opt_str(raw, &st->s[i]);
    case 'B': {
        Buf b = {0};
        bool ok = unescape(raw, &b) && b.len == 1;
        if (ok) st->u[i] = (unsigned char)b.p[0];
        buf_free(&b);
        return ok;
    }
    case '8': return parse_uint(raw, 255, &st->u[i]);
    case 'Z': return parse_uint(raw, UINT64_MAX, &st->u[i]);
    case 'b':
        if (strcmp(raw, "0") == 0) st->u[i] = 0;
        else if (strcmp(raw, "1") == 0) st->u[i] = 1;
        else return false;
        return true;
    }
    return false;
}

static bool parse_op(char **tok, size_t ntok, Step *st, const char **err) {
    const char *cmd = tok[0];
    char **args = tok + 1;
    size_t nargs = ntok - 1;
    for (size_t k = 0; k < sizeof OPS / sizeof OPS[0]; k++) {
        if (strcmp(OPS[k].name, cmd) != 0) continue;
        st->op = OPS[k].op;
        const char *sig = OPS[k].sig;
        if (strcmp(sig, "V") == 0) {
            if (nargs == 0) {
                st->dk = DP_SAVED;
                return true;
            }
            if (nargs != 1) {
                *err = "参数个数不符";
                return false;
            }
            if (strcmp(args[0], "@saved") == 0) st->dk = DP_SAVED;
            else if (strcmp(args[0], "@bad") == 0) st->dk = DP_BAD;
            else if (strcmp(args[0], "-") == 0) st->dk = DP_NULL;
            else {
                *err = "save_user_dict 只接受 @saved/@bad/-";
                return false;
            }
            return true;
        }
        if (strcmp(sig, "L") == 0) {
            if (nargs != 1) {
                *err = "参数个数不符";
                return false;
            }
            if (strcmp(args[0], "@saved") == 0) st->dk = DP_SAVED;
            else if (strcmp(args[0], "@missing") == 0) st->dk = DP_MISSING;
            else if (strcmp(args[0], "@bad") == 0) st->dk = DP_BAD;
            else if (strcmp(args[0], "-") == 0) st->dk = DP_NULL;
            else {
                Buf b = {0};
                bool ok = unescape(args[0], &b);
                if (ok) {
                    st->dk = DP_LITERAL;
                    st->lit = to_cstring(&b);
                }
                buf_free(&b);
                if (!ok) *err = "参数不合语法";
                return ok;
            }
            return true;
        }
        if (strlen(sig) != nargs) {
            *err = "参数个数不符";
            return false;
        }
        for (size_t i = 0; i < nargs; i++) {
            if (!parse_arg(sig[i], args[i], st, i)) {
                *err = "参数不合语法";
                return false;
            }
        }
        return true;
    }
    *err = "未知命令";
    return false;
}

static bool parse_script(const char *content, size_t len, Steps *out, Buf *errmsg) {
    if (!utf8_valid((const unsigned char *)content, len)) {
        buf_puts(errmsg, "脚本不是合法 UTF-8");
        return false;
    }
    size_t line_no = 0;
    size_t pos = 0;
    char **tok = NULL;
    size_t tokcap = 0;
    bool ok = true;
    for (;;) {
        line_no++;
        const char *nl = memchr(content + pos, '\n', len - pos);
        size_t end = nl ? (size_t)(nl - content) : len;
        size_t a = pos, b = end;
        if (b > a && content[b - 1] == '\r') b--;
        while (a < b && (content[a] == ' ' || content[a] == '\t')) a++;
        while (b > a && (content[b - 1] == ' ' || content[b - 1] == '\t')) b--;
        if (b > a && content[a] != '#') {
            for (size_t i = a; i < b; i++) {
                unsigned char c = (unsigned char)content[i];
                if (c != '\t' && (c < 0x20 || c == 0x7f)) {
                    buf_printf(errmsg, "第 %zu 行含控制字符", line_no);
                    ok = false;
                    goto done;
                }
            }
            char *line = xstrndup(content + a, b - a);
            size_t ntok = 0;
            for (char *p = line; *p;) {
                while (*p == ' ' || *p == '\t') *p++ = '\0';
                if (!*p) break;
                if (ntok == tokcap) {
                    tokcap = tokcap ? tokcap * 2 : 8;
                    tok = xrealloc(tok, tokcap * sizeof *tok);
                }
                tok[ntok++] = p;
                while (*p && *p != ' ' && *p != '\t') p++;
            }
            Step st;
            memset(&st, 0, sizeof st);
            st.line_no = line_no;
            const char *err = "";
            if (!parse_op(tok, ntok, &st, &err)) {
                buf_printf(errmsg, "第 %zu 行: %s: %s", line_no, err, tok[0]);
                free(st.s[0]);
                free(st.s[1]);
                free(st.lit);
                free(line);
                ok = false;
                goto done;
            }
            Buf echo = {0};
            for (size_t i = 0; i < ntok; i++) {
                if (i) buf_putc(&echo, ' ');
                buf_puts(&echo, tok[i]);
            }
            st.echo = echo.p;
            free(line);
            if (out->n == out->cap) {
                out->cap = out->cap ? out->cap * 2 : 64;
                out->v = xrealloc(out->v, out->cap * sizeof *out->v);
            }
            out->v[out->n++] = st;
        }
        if (!nl) break;
        pos = end + 1;
    }
done:
    free(tok);
    return ok;
}

/* ==================== 输出（§4.1） ==================== */

static void put_escaped(Buf *o, const char *s) {
    const unsigned char *p = (const unsigned char *)s;
    size_t n = strlen(s);
    for (size_t i = 0; i < n;) {
        size_t l = utf8_char_len(p + i, n - i);
        if (!l) {
            buf_printf(o, "\\x%02x", p[i]);
            i++;
            continue;
        }
        unsigned char c = p[i];
        if (l == 1) {
            switch (c) {
            case '\\': buf_puts(o, "\\\\"); break;
            case '"': buf_puts(o, "\\\""); break;
            case '\n': buf_puts(o, "\\n"); break;
            case '\t': buf_puts(o, "\\t"); break;
            case '\r': buf_puts(o, "\\r"); break;
            default:
                if (c < 0x20 || c == 0x7f) buf_printf(o, "\\x%02x", c);
                else buf_putc(o, (char)c);
            }
        } else {
            buf_put(o, p + i, l);
        }
        i += l;
    }
}

static void put_q(Buf *o, const char *s) {
    if (!s) {
        buf_puts(o, "NULL");
        return;
    }
    buf_putc(o, '"');
    put_escaped(o, s);
    buf_putc(o, '"');
}

/* 打印并释放 FFI 返回的字符串（NULL 也照常交给 ffi_free_string，与 replay.rs 一致） */
static void put_take(Buf *o, char *s) {
    put_q(o, s);
    F(ffi_free_string)(s);
}

static const char *b2s(bool b) { return b ? "true" : "false"; }

/* ==================== 用户词典规范化（§4.5，仿 serde_json） ==================== */

typedef struct {
    Buf code, text;
    uint32_t weight, use_count;
    bool custom;
} Entry;

typedef struct {
    Entry *v;
    size_t n, cap;
} EntryVec;

typedef struct {
    Buf key;
    EntryVec vec;
    size_t idx;
} MapItem;

typedef struct {
    MapItem *v;
    size_t n, cap;
} Map;

static void entry_free(Entry *e) {
    buf_free(&e->code);
    buf_free(&e->text);
}

static void vec_free(EntryVec *v) {
    for (size_t i = 0; i < v->n; i++) entry_free(&v->v[i]);
    free(v->v);
    v->v = NULL;
    v->n = v->cap = 0;
}

static void map_free(Map *m) {
    for (size_t i = 0; i < m->n; i++) {
        buf_free(&m->v[i].key);
        vec_free(&m->v[i].vec);
    }
    free(m->v);
    m->v = NULL;
    m->n = m->cap = 0;
}

typedef struct {
    const unsigned char *p, *end;
} JP;

static void jws(JP *j) {
    while (j->p < j->end && (*j->p == ' ' || *j->p == '\n' || *j->p == '\t' || *j->p == '\r')) j->p++;
}

static int jpeek(const JP *j) { return j->p < j->end ? *j->p : -1; }

static bool jeat(JP *j, int c) {
    jws(j);
    if (jpeek(j) != c) return false;
    j->p++;
    return true;
}

static bool jhex4(JP *j, unsigned *out) {
    if (j->end - j->p < 4) return false;
    unsigned v = 0;
    for (int i = 0; i < 4; i++) {
        int h = hexval(j->p[i]);
        if (h < 0) return false;
        v = v * 16 + (unsigned)h;
    }
    j->p += 4;
    *out = v;
    return true;
}

static void put_utf8(Buf *b, unsigned cp) {
    unsigned char t[4];
    size_t n;
    if (cp < 0x80) {
        t[0] = (unsigned char)cp;
        n = 1;
    } else if (cp < 0x800) {
        t[0] = (unsigned char)(0xC0 | (cp >> 6));
        t[1] = (unsigned char)(0x80 | (cp & 0x3F));
        n = 2;
    } else if (cp < 0x10000) {
        t[0] = (unsigned char)(0xE0 | (cp >> 12));
        t[1] = (unsigned char)(0x80 | ((cp >> 6) & 0x3F));
        t[2] = (unsigned char)(0x80 | (cp & 0x3F));
        n = 3;
    } else {
        t[0] = (unsigned char)(0xF0 | (cp >> 18));
        t[1] = (unsigned char)(0x80 | ((cp >> 12) & 0x3F));
        t[2] = (unsigned char)(0x80 | ((cp >> 6) & 0x3F));
        t[3] = (unsigned char)(0x80 | (cp & 0x3F));
        n = 4;
    }
    buf_put(b, t, n);
}

/* 类型化字符串（serde_json parse_str，validate=true：孤立代理项报错）；开头 '"' 已吃掉 */
static bool jstr_body(JP *j, Buf *out) {
    out->len = 0;
    buf_reserve(out, 0);
    out->p[0] = '\0';
    for (;;) {
        if (j->p >= j->end) return false;
        unsigned char c = *j->p++;
        if (c == '"') return true;
        if (c < 0x20) return false;
        if (c != '\\') {
            buf_putc(out, (char)c);
            continue;
        }
        if (j->p >= j->end) return false;
        c = *j->p++;
        switch (c) {
        case '"': buf_putc(out, '"'); break;
        case '\\': buf_putc(out, '\\'); break;
        case '/': buf_putc(out, '/'); break;
        case 'b': buf_putc(out, '\b'); break;
        case 'f': buf_putc(out, '\f'); break;
        case 'n': buf_putc(out, '\n'); break;
        case 'r': buf_putc(out, '\r'); break;
        case 't': buf_putc(out, '\t'); break;
        case 'u': {
            unsigned n1;
            if (!jhex4(j, &n1)) return false;
            if (n1 >= 0xDC00 && n1 <= 0xDFFF) return false;
            if (n1 >= 0xD800 && n1 <= 0xDBFF) {
                unsigned n2;
                if (j->end - j->p < 2 || j->p[0] != '\\' || j->p[1] != 'u') return false;
                j->p += 2;
                if (!jhex4(j, &n2)) return false;
                if (n2 < 0xDC00 || n2 > 0xDFFF) return false;
                put_utf8(out, (((n1 - 0xD800) << 10) | (n2 - 0xDC00)) + 0x10000);
            } else {
                put_utf8(out, n1);
            }
            break;
        }
        default: return false;
        }
    }
}

static bool jstr_value(JP *j, Buf *out) {
    if (!jeat(j, '"')) return false;
    return jstr_body(j, out);
}

/* 被忽略的字符串（serde_json ignore_str：只校验转义语法，不校验代理项配对）；开头 '"' 已吃掉 */
static bool jskip_str(JP *j) {
    for (;;) {
        if (j->p >= j->end) return false;
        unsigned char c = *j->p++;
        if (c == '"') return true;
        if (c < 0x20) return false;
        if (c != '\\') continue;
        if (j->p >= j->end) return false;
        c = *j->p++;
        if (c == 'u') {
            unsigned v;
            if (!jhex4(j, &v)) return false;
        } else if (!strchr("\"\\/bfnrt", c) || c == '\0') {
            return false;
        }
    }
}

static bool jdigits(JP *j) {
    bool any = false;
    while (j->p < j->end && *j->p >= '0' && *j->p <= '9') {
        j->p++;
        any = true;
    }
    return any;
}

/* 被忽略的数字（serde_json ignore_integer / ignore_decimal / ignore_exponent） */
static bool jskip_number(JP *j) {
    if (jpeek(j) == '-') j->p++;
    int c = jpeek(j);
    if (c == '0') {
        j->p++;
        c = jpeek(j);
        if (c >= '0' && c <= '9') return false;
    } else if (c >= '1' && c <= '9') {
        jdigits(j);
    } else {
        return false;
    }
    if (jpeek(j) == '.') {
        j->p++;
        if (!jdigits(j)) return false;
    }
    c = jpeek(j);
    if (c == 'e' || c == 'E') {
        j->p++;
        c = jpeek(j);
        if (c == '+' || c == '-') j->p++;
        if (!jdigits(j)) return false;
    }
    return true;
}

static bool jlit(JP *j, const char *s) {
    size_t n = strlen(s);
    if ((size_t)(j->end - j->p) < n || memcmp(j->p, s, n) != 0) return false;
    j->p += n;
    return true;
}

static bool jskip_key(JP *j) {
    if (!jeat(j, '"')) return false;
    if (!jskip_str(j)) return false;
    return jeat(j, ':');
}

/* 被忽略的任意值（serde_json ignore_value：迭代实现，无递归深度限制） */
static bool jskip_value(JP *j) {
    Buf stack = {0};
    bool ok = false;
    for (;;) {
        /* 解析一个值的开头 */
        jws(j);
        int c = jpeek(j);
        bool scalar_done = true;
        if (c == '[' || c == '{') {
            j->p++;
            jws(j);
            if (jpeek(j) == (c == '[' ? ']' : '}')) {
                j->p++;
            } else {
                buf_putc(&stack, (char)c);
                if (c == '{' && !jskip_key(j)) goto out;
                scalar_done = false;
            }
        } else if (c == 'n') {
            if (!jlit(j, "null")) goto out;
        } else if (c == 't') {
            if (!jlit(j, "true")) goto out;
        } else if (c == 'f') {
            if (!jlit(j, "false")) goto out;
        } else if (c == '-' || (c >= '0' && c <= '9')) {
            if (!jskip_number(j)) goto out;
        } else if (c == '"') {
            j->p++;
            if (!jskip_str(j)) goto out;
        } else {
            goto out;
        }
        if (!scalar_done) continue;
        /* 一个值结束：处理外层容器的逗号 / 结束符 */
        for (;;) {
            if (stack.len == 0) {
                ok = true;
                goto out;
            }
            char top = stack.p[stack.len - 1];
            jws(j);
            c = jpeek(j);
            if (c == ',') {
                j->p++;
                if (top == '{' && !jskip_key(j)) goto out;
                break;
            }
            if ((top == '[' && c == ']') || (top == '{' && c == '}')) {
                j->p++;
                stack.len--;
                continue;
            }
            goto out;
        }
    }
out:
    buf_free(&stack);
    return ok;
}

/* u32（serde_json deserialize_number → u32 visitor）：
 * 负数（含 -0，被解析为 f64）、小数、指数、超出 u32 范围均报错 */
static bool ju32(JP *j, uint32_t *out) {
    jws(j);
    int c = jpeek(j);
    if (c < '0' || c > '9') return false;
    uint64_t v = 0;
    if (c == '0') {
        j->p++;
        c = jpeek(j);
        if (c >= '0' && c <= '9') return false;
    } else {
        while ((c = jpeek(j)) >= '0' && c <= '9') {
            v = v * 10 + (uint64_t)(c - '0');
            if (v > UINT32_MAX) return false;
            j->p++;
        }
    }
    c = jpeek(j);
    if (c == '.' || c == 'e' || c == 'E') return false;
    *out = (uint32_t)v;
    return true;
}

static bool jbool(JP *j, bool *out) {
    jws(j);
    if (jpeek(j) == 't' && jlit(j, "true")) {
        *out = true;
        return true;
    }
    if (jpeek(j) == 'f' && jlit(j, "false")) {
        *out = false;
        return true;
    }
    return false;
}

/* serde_json SeqAccess::has_next_element：1=有元素，0=遇到 ']'（未吃掉），-1=错误 */
static int jseq_next(JP *j, bool *first, int close) {
    jws(j);
    int c = jpeek(j);
    if (c < 0) return -1;
    if (c == close) return 0;
    if (*first) {
        *first = false;
        return 1;
    }
    if (c != ',') return -1;
    j->p++;
    jws(j);
    c = jpeek(j);
    if (c < 0 || c == close) return -1;
    return 1;
}

/* serde_json MapAccess::next_key：同上，并读入键（类型化字符串）与 ':' */
static int jmap_next_key(JP *j, bool *first, Buf *key) {
    int r = jseq_next(j, first, '}');
    if (r != 1) return r;
    if (!jstr_value(j, key)) return -1;
    if (!jeat(j, ':')) return -1;
    return 1;
}

static bool key_is(const Buf *k, const char *name) {
    size_t n = strlen(name);
    return k->len == n && memcmp(k->p, name, n) == 0;
}

/* UserEntry：派生 Deserialize，无 deny_unknown_fields；custom 为 #[serde(default)]。
 * 对象形式：未知字段忽略、重复字段报错、缺必填字段报错；
 * 数组形式（serde 派生结构体也接受序列）：按 code,text,weight,use_count[,custom] 顺序。 */
static bool jentry(JP *j, Entry *e) {
    jws(j);
    int c = jpeek(j);
    bool first = true;
    if (c == '[') {
        j->p++;
        if (jseq_next(j, &first, ']') != 1 || !jstr_value(j, &e->code)) return false;
        if (jseq_next(j, &first, ']') != 1 || !jstr_value(j, &e->text)) return false;
        if (jseq_next(j, &first, ']') != 1 || !ju32(j, &e->weight)) return false;
        if (jseq_next(j, &first, ']') != 1 || !ju32(j, &e->use_count)) return false;
        int r = jseq_next(j, &first, ']');
        if (r < 0) return false;
        e->custom = false;
        if (r == 1 && !jbool(j, &e->custom)) return false;
        return jeat(j, ']');
    }
    if (c != '{') return false;
    j->p++;
    bool has_code = false, has_text = false, has_weight = false, has_use = false, has_custom = false;
    Buf key = {0};
    bool ok = false;
    for (;;) {
        int r = jmap_next_key(j, &first, &key);
        if (r < 0) goto out;
        if (r == 0) break;
        if (key_is(&key, "code")) {
            if (has_code || !jstr_value(j, &e->code)) goto out;
            has_code = true;
        } else if (key_is(&key, "text")) {
            if (has_text || !jstr_value(j, &e->text)) goto out;
            has_text = true;
        } else if (key_is(&key, "weight")) {
            if (has_weight || !ju32(j, &e->weight)) goto out;
            has_weight = true;
        } else if (key_is(&key, "use_count")) {
            if (has_use || !ju32(j, &e->use_count)) goto out;
            has_use = true;
        } else if (key_is(&key, "custom")) {
            if (has_custom || !jbool(j, &e->custom)) goto out;
            has_custom = true;
        } else if (!jskip_value(j)) {
            goto out;
        }
    }
    if (!jeat(j, '}')) goto out;
    if (!has_custom) e->custom = false;
    ok = has_code && has_text && has_weight && has_use;
out:
    buf_free(&key);
    return ok;
}

static bool jvec(JP *j, EntryVec *v) {
    if (!jeat(j, '[')) return false;
    bool first = true;
    for (;;) {
        int r = jseq_next(j, &first, ']');
        if (r < 0) return false;
        if (r == 0) break;
        if (v->n == v->cap) {
            v->cap = v->cap ? v->cap * 2 : 4;
            v->v = xrealloc(v->v, v->cap * sizeof *v->v);
        }
        Entry *e = &v->v[v->n++];
        memset(e, 0, sizeof *e);
        if (!jentry(j, e)) return false;
    }
    return jeat(j, ']');
}

/* BTreeMap<String, Vec<UserEntry>>：重复键后者覆盖前者（BTreeMap::insert） */
static bool jentries(JP *j, Map *m) {
    if (!jeat(j, '{')) return false;
    bool first = true;
    for (;;) {
        if (m->n == m->cap) {
            m->cap = m->cap ? m->cap * 2 : 16;
            m->v = xrealloc(m->v, m->cap * sizeof *m->v);
        }
        MapItem *it = &m->v[m->n];
        memset(it, 0, sizeof *it);
        it->idx = m->n;
        m->n++;
        int r = jmap_next_key(j, &first, &it->key);
        if (r <= 0) {
            buf_free(&it->key);
            m->n--;
            if (r < 0) return false;
            break;
        }
        if (!jvec(j, &it->vec)) return false;
    }
    return jeat(j, '}');
}

/* CanonDict { entries }：对象形式（未知字段忽略、重复 entries 报错、缺失报错）或单元素数组形式 */
static bool jcanon(JP *j, Map *m) {
    jws(j);
    int c = jpeek(j);
    bool first = true;
    if (c == '[') {
        j->p++;
        if (jseq_next(j, &first, ']') != 1 || !jentries(j, m)) return false;
        return jeat(j, ']');
    }
    if (c != '{') return false;
    j->p++;
    bool seen = false, ok = false;
    Buf key = {0};
    for (;;) {
        int r = jmap_next_key(j, &first, &key);
        if (r < 0) goto out;
        if (r == 0) break;
        if (key_is(&key, "entries")) {
            if (seen || !jentries(j, m)) goto out;
            seen = true;
        } else if (!jskip_value(j)) {
            goto out;
        }
    }
    ok = jeat(j, '}') && seen;
out:
    buf_free(&key);
    return ok;
}

static int item_cmp(const void *a, const void *b) {
    const MapItem *x = a, *y = b;
    size_t n = x->key.len < y->key.len ? x->key.len : y->key.len;
    int r = memcmp(x->key.p, y->key.p, n);
    if (r) return r;
    if (x->key.len != y->key.len) return x->key.len < y->key.len ? -1 : 1;
    return x->idx < y->idx ? -1 : (x->idx > y->idx);
}

/* serde_json 字符串转义 */
static void json_q(Buf *o, const Buf *s) {
    buf_putc(o, '"');
    for (size_t i = 0; i < s->len; i++) {
        unsigned char c = (unsigned char)s->p[i];
        switch (c) {
        case '"': buf_puts(o, "\\\""); break;
        case '\\': buf_puts(o, "\\\\"); break;
        case '\b': buf_puts(o, "\\b"); break;
        case '\f': buf_puts(o, "\\f"); break;
        case '\n': buf_puts(o, "\\n"); break;
        case '\r': buf_puts(o, "\\r"); break;
        case '\t': buf_puts(o, "\\t"); break;
        default:
            if (c < 0x20) buf_printf(o, "\\u%04x", c);
            else buf_putc(o, (char)c);
        }
    }
    buf_putc(o, '"');
}

/* serde_json::to_string_pretty(&CanonDict) */
static void json_pretty(Buf *o, const Map *m) {
    buf_puts(o, "{\n  \"entries\": ");
    if (m->n == 0) {
        buf_puts(o, "{}");
    } else {
        buf_puts(o, "{\n");
        for (size_t i = 0; i < m->n; i++) {
            if (i) buf_puts(o, ",\n");
            buf_puts(o, "    ");
            json_q(o, &m->v[i].key);
            buf_puts(o, ": ");
            const EntryVec *v = &m->v[i].vec;
            if (v->n == 0) {
                buf_puts(o, "[]");
                continue;
            }
            buf_puts(o, "[\n");
            for (size_t k = 0; k < v->n; k++) {
                const Entry *e = &v->v[k];
                if (k) buf_puts(o, ",\n");
                buf_puts(o, "      {\n        \"code\": ");
                json_q(o, &e->code);
                buf_puts(o, ",\n        \"text\": ");
                json_q(o, &e->text);
                buf_printf(o, ",\n        \"weight\": %" PRIu32 ",\n        \"use_count\": %" PRIu32, e->weight,
                           e->use_count);
                if (e->custom) buf_puts(o, ",\n        \"custom\": true");
                buf_puts(o, "\n      }");
            }
            buf_puts(o, "\n    ]");
        }
        buf_puts(o, "\n  }");
    }
    buf_puts(o, "\n}");
}

static bool read_file(const char *path, Buf *out) {
    FILE *f = fopen(path, "rb");
    if (!f) return false;
    char tmp[65536];
    size_t n;
    while ((n = fread(tmp, 1, sizeof tmp, f)) > 0) buf_put(out, tmp, n);
    bool ok = !ferror(f);
    fclose(f);
    if (ok && !out->p) buf_reserve(out, 0), out->p[0] = '\0';
    return ok;
}

/* 规范化文本写入 o；失败时写 "<unparseable>" */
static void canonical_dict(const char *path, Buf *o) {
    Buf raw = {0};
    Map m = {0};
    bool ok = path && read_file(path, &raw) && utf8_valid((const unsigned char *)raw.p, raw.len);
    if (ok) {
        JP j = {(const unsigned char *)raw.p, (const unsigned char *)raw.p + raw.len};
        ok = jcanon(&j, &m);
        if (ok) {
            jws(&j);
            ok = j.p == j.end;
        }
    }
    if (ok) {
        /* 按键字节序排序；同键保留最后出现者 */
        qsort(m.v, m.n, sizeof *m.v, item_cmp);
        size_t w = 0;
        for (size_t i = 0; i < m.n; i++) {
            if (i + 1 < m.n && m.v[i].key.len == m.v[i + 1].key.len &&
                memcmp(m.v[i].key.p, m.v[i + 1].key.p, m.v[i].key.len) == 0) {
                buf_free(&m.v[i].key);
                vec_free(&m.v[i].vec);
                continue;
            }
            m.v[w++] = m.v[i];
        }
        m.n = w;
        json_pretty(o, &m);
    } else {
        buf_puts(o, "<unparseable>");
    }
    map_free(&m);
    buf_free(&raw);
}

/* ==================== 执行（§3 §4） ==================== */

typedef struct {
    char *dir, *saved, *missing, *bad;
    Buf out;
} Ctx;

static const char *dict_path(const Ctx *c, const Step *st) {
    switch (st->dk) {
    case DP_SAVED: return c->saved;
    case DP_MISSING: return c->missing;
    case DP_BAD: return c->bad;
    case DP_NULL: return NULL;
    case DP_LITERAL: return st->lit;
    }
    return NULL;
}

static void put_result(Buf *o, FfiResult r) {
    buf_puts(o, "  ret ");
    switch (r.action) {
    case FFI_ACTION_COMMIT: buf_puts(o, "COMMIT"); break;
    case FFI_ACTION_UPDATE_CANDIDATES: buf_puts(o, "UPDATE_CANDIDATES"); break;
    case FFI_ACTION_RESET: buf_puts(o, "RESET"); break;
    case FFI_ACTION_UNHANDLED: buf_puts(o, "UNHANDLED"); break;
    default: buf_printf(o, "UNKNOWN(%d)", (int)r.action); break;
    }
    buf_putc(o, ' ');
    put_take(o, r.text);
    buf_putc(o, '\n');
}

#define TIMED(stmt)                   \
    do {                              \
        uint64_t t0_ = now_ns();      \
        stmt;                         \
        *main_ns = now_ns() - t0_;    \
    } while (0)

#define RESULT_OP(KIND, call)                 \
    case KIND: {                              \
        FfiResult r_;                         \
        TIMED(r_ = call);                     \
        put_result(o, r_);                    \
        break;                                \
    }

#define BOOL_OP(KIND, call)                                  \
    case KIND: {                                             \
        bool v_;                                             \
        TIMED(v_ = call);                                    \
        buf_printf(o, "  ret %s\n", b2s(v_));                \
        break;                                               \
    }

#define VOID_OP(KIND, call)            \
    case KIND:                         \
        TIMED(call);                   \
        buf_puts(o, "  ret void\n");   \
        break;

#define STR_OP(KIND, call)             \
    case KIND: {                       \
        char *s_;                      \
        TIMED(s_ = call);              \
        buf_puts(o, "  ret ");         \
        put_take(o, s_);               \
        buf_putc(o, '\n');             \
        break;                         \
    }

static void run_step(Ctx *c, const Step *st, uint64_t *main_ns) {
    Buf *o = &c->out;
    const uint64_t *u = st->u;
    switch (st->op) {
    case OP_INIT: {
        int64_t r;
        TIMED(r = F(ffi_init)(st->s[0]));
        buf_printf(o, "  ret %" PRId64 "\n", r);
        break;
    }
    case OP_INIT_PINYIN: {
        int64_t r;
        TIMED(r = F(ffi_init_with_pinyin)(st->s[0], st->s[1]));
        buf_printf(o, "  ret %" PRId64 "\n", r);
        break;
    }
    BOOL_OP(OP_HAS_PINYIN, F(ffi_has_pinyin)())
    RESULT_OP(OP_KEY, F(ffi_handle_key)((char)u[0]))
    RESULT_OP(OP_SPACE, F(ffi_handle_space)())
    RESULT_OP(OP_NUMBER, F(ffi_handle_number)((uint8_t)u[0]))
    RESULT_OP(OP_BACKSPACE, F(ffi_handle_backspace)())
    RESULT_OP(OP_ESCAPE, F(ffi_handle_escape)())
    RESULT_OP(OP_ENTER, F(ffi_handle_enter)())
    RESULT_OP(OP_PUNCT, F(ffi_handle_punctuation)((char)u[0]))
    RESULT_OP(OP_SEMICOLON, F(ffi_handle_semicolon)())
    RESULT_OP(OP_QUOTE, F(ffi_handle_quote)())
    RESULT_OP(OP_NEXT_PAGE, F(ffi_next_page)())
    RESULT_OP(OP_PREV_PAGE, F(ffi_prev_page)())
    VOID_OP(OP_TOGGLE_MODE, F(ffi_toggle_mode)())
    BOOL_OP(OP_TOGGLE_CHINESE_PUNCT, F(ffi_toggle_chinese_punct)())
    BOOL_OP(OP_GET_CHINESE_PUNCT, F(ffi_get_chinese_punct)())
    VOID_OP(OP_SET_CHINESE_PUNCT, F(ffi_set_chinese_punct)(u[0] != 0))
    BOOL_OP(OP_TOGGLE_FULL_WIDTH, F(ffi_toggle_full_width)())
    BOOL_OP(OP_GET_FULL_WIDTH, F(ffi_get_full_width)())
    BOOL_OP(OP_TOGGLE_TRADITIONAL, F(ffi_toggle_traditional)())
    VOID_OP(OP_SET_TRADITIONAL, F(ffi_set_traditional)(u[0] != 0))
    BOOL_OP(OP_GET_TRADITIONAL, F(ffi_get_traditional)())
    BOOL_OP(OP_TAKE_BEEP, F(ffi_take_beep)())
    case OP_GET_MODE: {
        uint8_t m;
        TIMED(m = F(ffi_get_mode)());
        buf_printf(o, "  ret %u\n", (unsigned)m);
        break;
    }
    STR_OP(OP_GET_BUFFER, F(ffi_get_buffer)())
    case OP_GET_CANDIDATES: {
        FfiCandidateList l;
        TIMED(l = F(ffi_get_candidates)());
        size_t n = (l.candidates && l.count) ? l.count : 0;
        buf_printf(o, "  ret list %zu\n", n);
        for (size_t i = 0; i < n; i++) {
            buf_printf(o, "  ret.%zu ", i);
            put_q(o, l.candidates[i].text);
            buf_puts(o, " code=");
            put_q(o, l.candidates[i].code);
            buf_printf(o, " user=%s\n", b2s(l.candidates[i].is_user));
        }
        F(ffi_free_candidate_list)(l);
        break;
    }
    STR_OP(OP_GET_CANDIDATE_HINT, F(ffi_get_candidate_hint)((size_t)u[0]))
    VOID_OP(OP_SET_CODE_HINT, F(ffi_set_code_hint)(u[0] != 0))
    VOID_OP(OP_SET_COMMON_CHARS_ONLY, F(ffi_set_common_chars_only)(u[0] != 0))
    VOID_OP(OP_SET_AUTO_PHRASE, F(ffi_set_auto_phrase)(u[0] != 0))
    VOID_OP(OP_SET_ASSOCIATION, F(ffi_set_association)(u[0] != 0))
    BOOL_OP(OP_IS_ASSOCIATING, F(ffi_is_associating)())
    VOID_OP(OP_BREAK_AUTO_PHRASE, F(ffi_break_auto_phrase)())
    STR_OP(OP_PREVIEW_WORD_CODE, F(ffi_preview_word_code)(st->s[0]))
    case OP_ADD_CUSTOM_WORD: {
        int32_t r;
        TIMED(r = F(ffi_add_custom_word)(st->s[0]));
        buf_printf(o, "  ret %" PRId32 "\n", r);
        break;
    }
    BOOL_OP(OP_REMOVE_CUSTOM_WORD, F(ffi_remove_custom_word)(st->s[0], st->s[1]))
    STR_OP(OP_LIST_CUSTOM_WORDS, F(ffi_list_custom_words)())
    VOID_OP(OP_SET_CONFIG, F(ffi_set_config)(u[0] != 0, u[1] != 0, (uint8_t)u[2], (uint8_t)u[3], (uint8_t)u[4],
                                              u[5] != 0))
    VOID_OP(OP_ADD_USER_WORD, F(ffi_add_user_word)(st->s[0], st->s[1]))
    case OP_SAVE_USER_DICT: {
        const char *path = dict_path(c, st);
        bool ok;
        TIMED(ok = F(ffi_save_user_dict)(path));
        buf_printf(o, "  ret %s\n", b2s(ok));
        if (ok) {
            Buf canon = {0};
            canonical_dict(path, &canon);
            const char *p = canon.p;
            for (;;) {
                const char *nl = strchr(p, '\n');
                size_t n = nl ? (size_t)(nl - p) : strlen(p);
                buf_puts(o, "  file | ");
                buf_put(o, p, n);
                buf_putc(o, '\n');
                if (!nl) break;
                p = nl + 1;
            }
            buf_free(&canon);
        }
        break;
    }
    BOOL_OP(OP_LOAD_USER_DICT, F(ffi_load_user_dict)(dict_path(c, st)))
    }
}

/* §4.4 状态快照（不调用 ffi_take_beep；调用顺序与 replay.rs 相同） */
static void snapshot(Ctx *c) {
    Buf *o = &c->out;
    uint8_t mode = F(ffi_get_mode)();
    buf_printf(o, "  state mode=%u buffer=", (unsigned)mode);
    put_take(o, F(ffi_get_buffer)());
    bool assoc = F(ffi_is_associating)();
    bool pinyin = F(ffi_has_pinyin)();
    bool cpunct = F(ffi_get_chinese_punct)();
    bool fullw = F(ffi_get_full_width)();
    bool trad = F(ffi_get_traditional)();
    buf_printf(o, " assoc=%s pinyin=%s cpunct=%s fullw=%s trad=%s\n", b2s(assoc), b2s(pinyin), b2s(cpunct),
               b2s(fullw), b2s(trad));
    FfiCandidateList l = F(ffi_get_candidates)();
    size_t n = (l.candidates && l.count) ? l.count : 0;
    Buf cands = {0};
    for (size_t i = 0; i < n; i++) {
        buf_printf(&cands, "  cand.%zu ", i);
        put_q(&cands, l.candidates[i].text);
        buf_puts(&cands, " code=");
        put_q(&cands, l.candidates[i].code);
        buf_printf(&cands, " user=%s\n", b2s(l.candidates[i].is_user));
    }
    F(ffi_free_candidate_list)(l);
    /* 列表已释放后再逐个取提示（与 replay.rs take_candidates 后再调 hint 的顺序一致） */
    const char *p = cands.p;
    for (size_t i = 0; i < n; i++) {
        const char *nl = strchr(p, '\n');
        buf_put(o, p, (size_t)(nl - p));
        buf_puts(o, " hint=");
        put_take(o, F(ffi_get_candidate_hint)(i));
        buf_putc(o, '\n');
        p = nl + 1;
    }
    buf_free(&cands);
}

/* ==================== 私有临时目录 ==================== */

static void remove_tree(const char *path) {
    struct stat sb;
    if (lstat(path, &sb) != 0) return;
    if (S_ISDIR(sb.st_mode)) {
        DIR *d = opendir(path);
        if (d) {
            struct dirent *de;
            while ((de = readdir(d)) != NULL) {
                if (strcmp(de->d_name, ".") == 0 || strcmp(de->d_name, "..") == 0) continue;
                Buf child = {0};
                buf_printf(&child, "%s/%s", path, de->d_name);
                remove_tree(child.p);
                buf_free(&child);
            }
            closedir(d);
        }
        rmdir(path);
    } else {
        unlink(path);
    }
}

static char *path_join(const char *a, const char *b) {
    Buf p = {0};
    buf_printf(&p, "%s/%s", a, b);
    return p.p;
}

static bool make_private_dir(Ctx *c) {
    const char *tmp = getenv("TMPDIR");
    if (!tmp || !*tmp) tmp = "/tmp";
    size_t n = strlen(tmp);
    while (n > 1 && tmp[n - 1] == '/') n--;
    Buf t = {0};
    buf_put(&t, tmp, n);
    buf_puts(&t, "/hangewubi-replay-abi-XXXXXX");
    if (!mkdtemp(t.p)) {
        buf_free(&t);
        return false;
    }
    c->dir = t.p;
    c->saved = path_join(c->dir, "user_dict.json");
    c->missing = path_join(c->dir, "missing.json");
    Buf bad = {0};
    buf_printf(&bad, "%s/no_such_dir/user_dict.json", c->dir);
    c->bad = bad.p;
    return true;
}

/* ==================== 统计 ==================== */

typedef struct {
    uint64_t *v;
    size_t n, cap;
} Samples;

static void samples_push(Samples *s, uint64_t x) {
    if (s->n == s->cap) {
        s->cap = s->cap ? s->cap * 2 : 1024;
        s->v = xrealloc(s->v, s->cap * sizeof *s->v);
    }
    s->v[s->n++] = x;
}

static int u64_cmp(const void *a, const void *b) {
    uint64_t x = *(const uint64_t *)a, y = *(const uint64_t *)b;
    return x < y ? -1 : (x > y);
}

/* 最近秩法：median = 第 ceil(n/2) 个，p99 = 第 ceil(0.99n) 个 */
static void stats(Samples *s, uint64_t *med, uint64_t *p99, uint64_t *mx) {
    *med = *p99 = *mx = 0;
    if (!s->n) return;
    qsort(s->v, s->n, sizeof *s->v, u64_cmp);
    *med = s->v[(s->n + 1) / 2 - 1];
    *p99 = s->v[(s->n * 99 + 99) / 100 - 1];
    *mx = s->v[s->n - 1];
}

static uint64_t rss_kb(void) {
#ifdef __APPLE__
    task_vm_info_data_t info;
    mach_msg_type_number_t cnt = TASK_VM_INFO_COUNT;
    if (task_info(mach_task_self(), TASK_VM_INFO, (task_info_t)&info, &cnt) == KERN_SUCCESS)
        return (uint64_t)info.phys_footprint / 1024;
#endif
    return 0;
}

static uint64_t malloc_in_use_kb(const Samples *a, const Samples *b) {
#ifdef __APPLE__
    malloc_statistics_t st;
    malloc_zone_statistics(NULL, &st);
    size_t own = (a->cap + b->cap) * sizeof(uint64_t);
    return st.size_in_use > own ? (uint64_t)(st.size_in_use - own) / 1024 : 0;
#else
    (void)a;
    (void)b;
    return 0;
#endif
}

static uint64_t maxrss_kb(void) {
    struct rusage ru;
    if (getrusage(RUSAGE_SELF, &ru) != 0) return 0;
#ifdef __APPLE__
    return (uint64_t)ru.ru_maxrss / 1024; /* macOS 单位为字节 */
#else
    return (uint64_t)ru.ru_maxrss; /* Linux 单位为 KB */
#endif
}

/* ==================== main ==================== */

static void usage(void) {
    fprintf(stderr, "用法: replay_abi [--repeat N] [--quiet] [--bench] <动态库路径> <脚本路径>（工作目录须为仓库根）\n");
}

int main(int argc, char **argv) {
    uint64_t repeat = 1;
    bool quiet = false, bench = false;
    int i = 1;
    for (; i < argc; i++) {
        if (strcmp(argv[i], "--repeat") == 0) {
            if (i + 1 >= argc || !parse_uint(argv[i + 1], 1000000000u, &repeat) || repeat == 0) {
                usage();
                return 2;
            }
            i++;
        } else if (strcmp(argv[i], "--quiet") == 0) {
            quiet = true;
        } else if (strcmp(argv[i], "--bench") == 0) {
            bench = true;
        } else if (strncmp(argv[i], "--", 2) == 0) {
            usage();
            return 2;
        } else {
            break;
        }
    }
    if (argc - i != 2) {
        usage();
        return 2;
    }
    const char *lib = argv[i], *script = argv[i + 1];

    Buf content = {0};
    if (!read_file(script, &content)) {
        fprintf(stderr, "读取脚本失败 %s: %s\n", script, strerror(errno));
        buf_free(&content);
        return 2;
    }
    Steps steps = {0};
    Buf err = {0};
    bool parsed = parse_script(content.p, content.len, &steps, &err);
    buf_free(&content);
    if (!parsed) {
        fprintf(stderr, "非法脚本 %s: %s\n", script, err.p ? err.p : "");
        buf_free(&err);
        steps_free(&steps);
        return 2;
    }
    buf_free(&err);

    if (!load_library(lib)) {
        steps_free(&steps);
        return 3;
    }

    Ctx c;
    memset(&c, 0, sizeof c);
    if (!make_private_dir(&c)) {
        fprintf(stderr, "创建私有临时目录失败: %s\n", strerror(errno));
        steps_free(&steps);
        return 2;
    }

    Samples main_s = {0}, snap_s = {0};
    uint64_t init_ns = 0;
    bool init_seen = false, io_ok = true;
    for (uint64_t pass = 0; pass < repeat; pass++) {
        bool emit = !quiet && pass == 0;
        for (size_t n = 0; n < steps.n; n++) {
            const Step *st = &steps.v[n];
            c.out.len = 0;
            buf_printf(&c.out, "#%zu L%zu %s\n", n + 1, st->line_no, st->echo);
            uint64_t main_ns = 0;
            run_step(&c, st, &main_ns);
            uint64_t t0 = now_ns();
            snapshot(&c);
            uint64_t snap_ns = now_ns() - t0;
            bool is_init = st->op == OP_INIT || st->op == OP_INIT_PINYIN;
            if (is_init) {
                if (!init_seen) init_ns = main_ns;
                init_seen = true;
            } else if (bench) {
                samples_push(&main_s, main_ns);
                samples_push(&snap_s, snap_ns);
            }
            if (emit && fwrite(c.out.p, 1, c.out.len, stdout) != c.out.len) io_ok = false;
        }
    }
    if (fflush(stdout) != 0) io_ok = false;
    remove_tree(c.dir);

    if (bench) {
        uint64_t med, p99, mx, smed, sp99, smx;
        size_t nsteps = main_s.n;
        stats(&main_s, &med, &p99, &mx);
        stats(&snap_s, &smed, &sp99, &smx);
        fprintf(stderr,
                "bench steps=%zu init_ns=%" PRIu64 " median_ns=%" PRIu64 " p99_ns=%" PRIu64 " max_ns=%" PRIu64
                " snapshot_median_ns=%" PRIu64 " snapshot_p99_ns=%" PRIu64 " snapshot_max_ns=%" PRIu64
                " rss_kb=%" PRIu64 " maxrss_kb=%" PRIu64 " malloc_kb=%" PRIu64 "\n",
                nsteps, init_ns, med, p99, mx, smed, sp99, smx, rss_kb(), maxrss_kb(),
                malloc_in_use_kb(&main_s, &snap_s));
    }

    free(main_s.v);
    free(snap_s.v);
    buf_free(&c.out);
    free(c.dir);
    free(c.saved);
    free(c.missing);
    free(c.bad);
    steps_free(&steps);
    return io_ok ? 0 : 1;
}
