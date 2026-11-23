/*
 * panic 不越界测试：加载以 `-tags hangewubi_testpanic` 构建的 Go 动态库，经环境变量
 * HANGEWUBI_TEST_PANIC 让指定入口在真实操作之后 panic，检查：进程不崩溃、该入口返回
 * src/ffi.rs 中 ffi_guard 的同一个安全默认值、组合状态被重置、之后引擎仍可正常使用。
 *
 * 用法：panic_test <动态库> <入口名>      （工作目录为仓库根；退出码 0 = 通过）
 */
#include <dlfcn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "hangewubi.h"

#define DECL(name) static __typeof__(name) *p_##name
#define LOAD(name)                                                       \
    do {                                                                 \
        p_##name = (__typeof__(name) *)dlsym(lib, #name);                \
        if (!p_##name) {                                                 \
            fprintf(stderr, "dlsym %s 失败: %s\n", #name, dlerror());   \
            exit(3);                                                     \
        }                                                                \
    } while (0)

DECL(ffi_init);
DECL(ffi_init_with_pinyin);
DECL(ffi_has_pinyin);
DECL(ffi_handle_key);
DECL(ffi_handle_space);
DECL(ffi_handle_number);
DECL(ffi_handle_backspace);
DECL(ffi_handle_escape);
DECL(ffi_handle_enter);
DECL(ffi_handle_punctuation);
DECL(ffi_handle_semicolon);
DECL(ffi_handle_quote);
DECL(ffi_next_page);
DECL(ffi_prev_page);
DECL(ffi_toggle_mode);
DECL(ffi_toggle_chinese_punct);
DECL(ffi_get_chinese_punct);
DECL(ffi_set_chinese_punct);
DECL(ffi_toggle_full_width);
DECL(ffi_get_full_width);
DECL(ffi_toggle_traditional);
DECL(ffi_set_traditional);
DECL(ffi_get_traditional);
DECL(ffi_take_beep);
DECL(ffi_get_mode);
DECL(ffi_get_buffer);
DECL(ffi_get_candidates);
DECL(ffi_get_candidate_hint);
DECL(ffi_set_code_hint);
DECL(ffi_set_common_chars_only);
DECL(ffi_set_auto_phrase);
DECL(ffi_set_association);
DECL(ffi_is_associating);
DECL(ffi_break_auto_phrase);
DECL(ffi_preview_word_code);
DECL(ffi_add_custom_word);
DECL(ffi_remove_custom_word);
DECL(ffi_list_custom_words);
DECL(ffi_free_string);
DECL(ffi_free_candidate_list);
DECL(ffi_set_config);
DECL(ffi_add_user_word);
DECL(ffi_save_user_dict);
DECL(ffi_load_user_dict);

static int failures;

static void check(int ok, const char *what) {
    if (!ok) {
        fprintf(stderr, "  失败: %s\n", what);
        failures++;
    }
}

static int is_unhandled(FfiResult r) { return r.action == FFI_ACTION_UNHANDLED && r.text == NULL; }

static const char *DICT = "data/wubi86.txt";

int main(int argc, char **argv) {
    if (argc != 3) {
        fprintf(stderr, "用法: %s <动态库> <入口名>\n", argv[0]);
        return 2;
    }
    const char *entry = argv[2];
    /* 搭建阶段会先调用一次 init / ffi_handle_key，故它们在第 2 次调用时 panic */
    char spec[128];
    int setup_used = strcmp(entry, "ffi_init") == 0 || strcmp(entry, "ffi_init_with_pinyin") == 0 ||
                     strcmp(entry, "ffi_handle_key") == 0;
    snprintf(spec, sizeof spec, "%s@%d", entry, setup_used ? 2 : 1);
    /* Go 运行时在 dyld 初始化时读取的是进程启动时的环境，setenv 后需重新 exec 自身才能生效 */
    const char *cur = getenv("HANGEWUBI_TEST_PANIC");
    if (cur == NULL || strcmp(cur, spec) != 0) {
        setenv("HANGEWUBI_TEST_PANIC", spec, 1);
        execv(argv[0], argv);
        perror("execv");
        return 3;
    }

    void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
    if (!lib) {
        fprintf(stderr, "dlopen 失败: %s\n", dlerror());
        return 3;
    }
    LOAD(ffi_init); LOAD(ffi_init_with_pinyin); LOAD(ffi_has_pinyin); LOAD(ffi_handle_key);
    LOAD(ffi_handle_space); LOAD(ffi_handle_number); LOAD(ffi_handle_backspace);
    LOAD(ffi_handle_escape); LOAD(ffi_handle_enter); LOAD(ffi_handle_punctuation);
    LOAD(ffi_handle_semicolon); LOAD(ffi_handle_quote); LOAD(ffi_next_page); LOAD(ffi_prev_page);
    LOAD(ffi_toggle_mode); LOAD(ffi_toggle_chinese_punct); LOAD(ffi_get_chinese_punct);
    LOAD(ffi_set_chinese_punct); LOAD(ffi_toggle_full_width); LOAD(ffi_get_full_width);
    LOAD(ffi_toggle_traditional); LOAD(ffi_set_traditional); LOAD(ffi_get_traditional);
    LOAD(ffi_take_beep); LOAD(ffi_get_mode); LOAD(ffi_get_buffer); LOAD(ffi_get_candidates);
    LOAD(ffi_get_candidate_hint); LOAD(ffi_set_code_hint); LOAD(ffi_set_common_chars_only);
    LOAD(ffi_set_auto_phrase); LOAD(ffi_set_association); LOAD(ffi_is_associating);
    LOAD(ffi_break_auto_phrase); LOAD(ffi_preview_word_code); LOAD(ffi_add_custom_word);
    LOAD(ffi_remove_custom_word); LOAD(ffi_list_custom_words); LOAD(ffi_free_string);
    LOAD(ffi_free_candidate_list); LOAD(ffi_set_config); LOAD(ffi_add_user_word);
    LOAD(ffi_save_user_dict); LOAD(ffi_load_user_dict);

    /* 搭建：初始化并输入 "a"，使引擎处于组合中间态 */
    int64_t n = strcmp(entry, "ffi_init") == 0 ? p_ffi_init(DICT) : p_ffi_init_with_pinyin(DICT, NULL);
    check(n > 0, "搭建 init 应成功");
    check(p_ffi_handle_key('a').action == FFI_ACTION_UPDATE_CANDIDATES, "搭建 key a");

    char dict_path[1024];
    const char *tmp = getenv("TMPDIR");
    snprintf(dict_path, sizeof dict_path, "%s/hangewubi-panic-XXXXXX", tmp && *tmp ? tmp : "/tmp");
    int fd = mkstemp(dict_path);
    check(fd >= 0, "mkstemp");

#define E(name) (strcmp(entry, #name) == 0)
    /* 被测调用：返回值必须是 ffi_guard 的安全默认值 */
    if (E(ffi_init)) check(p_ffi_init(DICT) == -1, "ffi_init → -1");
    else if (E(ffi_init_with_pinyin)) check(p_ffi_init_with_pinyin(DICT, NULL) == -1, "→ -1");
    else if (E(ffi_has_pinyin)) check(p_ffi_has_pinyin() == false, "→ false");
    else if (E(ffi_handle_key)) check(is_unhandled(p_ffi_handle_key('b')), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_space)) check(is_unhandled(p_ffi_handle_space()), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_number)) check(is_unhandled(p_ffi_handle_number(1)), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_backspace)) check(is_unhandled(p_ffi_handle_backspace()), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_escape)) check(is_unhandled(p_ffi_handle_escape()), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_enter)) check(is_unhandled(p_ffi_handle_enter()), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_punctuation)) check(is_unhandled(p_ffi_handle_punctuation(',')), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_semicolon)) check(is_unhandled(p_ffi_handle_semicolon()), "→ UNHANDLED/NULL");
    else if (E(ffi_handle_quote)) check(is_unhandled(p_ffi_handle_quote()), "→ UNHANDLED/NULL");
    else if (E(ffi_next_page)) check(is_unhandled(p_ffi_next_page()), "→ UNHANDLED/NULL");
    else if (E(ffi_prev_page)) check(is_unhandled(p_ffi_prev_page()), "→ UNHANDLED/NULL");
    else if (E(ffi_toggle_mode)) p_ffi_toggle_mode();
    else if (E(ffi_toggle_chinese_punct)) check(p_ffi_toggle_chinese_punct() == true, "→ true");
    else if (E(ffi_get_chinese_punct)) {
        p_ffi_set_chinese_punct(false);
        check(p_ffi_get_chinese_punct() == true, "→ true");
    }
    else if (E(ffi_set_chinese_punct)) p_ffi_set_chinese_punct(false);
    else if (E(ffi_toggle_full_width)) check(p_ffi_toggle_full_width() == false, "→ false");
    else if (E(ffi_get_full_width)) {
        p_ffi_toggle_full_width();
        check(p_ffi_get_full_width() == false, "→ false");
    }
    else if (E(ffi_toggle_traditional)) check(p_ffi_toggle_traditional() == false, "→ false");
    else if (E(ffi_set_traditional)) p_ffi_set_traditional(true);
    else if (E(ffi_get_traditional)) {
        p_ffi_set_traditional(true);
        check(p_ffi_get_traditional() == false, "→ false");
    }
    else if (E(ffi_take_beep)) check(p_ffi_take_beep() == false, "→ false");
    else if (E(ffi_get_mode)) {
        p_ffi_toggle_mode();
        check(p_ffi_get_mode() == 0, "→ 0");
    }
    else if (E(ffi_get_buffer)) check(p_ffi_get_buffer() == NULL, "→ NULL");
    else if (E(ffi_get_candidates)) {
        FfiCandidateList l = p_ffi_get_candidates();
        check(l.candidates == NULL && l.count == 0, "→ {NULL, 0}");
    }
    else if (E(ffi_get_candidate_hint)) check(p_ffi_get_candidate_hint(1) == NULL, "→ NULL");
    else if (E(ffi_set_code_hint)) p_ffi_set_code_hint(false);
    else if (E(ffi_set_common_chars_only)) p_ffi_set_common_chars_only(true);
    else if (E(ffi_set_auto_phrase)) p_ffi_set_auto_phrase(true);
    else if (E(ffi_set_association)) p_ffi_set_association(true);
    else if (E(ffi_is_associating)) check(p_ffi_is_associating() == false, "→ false");
    else if (E(ffi_break_auto_phrase)) p_ffi_break_auto_phrase();
    else if (E(ffi_preview_word_code)) check(p_ffi_preview_word_code("中国") == NULL, "→ NULL");
    else if (E(ffi_add_custom_word)) check(p_ffi_add_custom_word("晗戈") == -1, "→ -1");
    else if (E(ffi_remove_custom_word)) {
        check(p_ffi_add_custom_word("晗戈") == 0, "搭建 add_custom_word");
        char *code = p_ffi_preview_word_code("晗戈");
        check(code != NULL, "搭建 preview");
        check(p_ffi_remove_custom_word("晗戈", code) == false, "→ false");
        p_ffi_free_string(code);
    }
    else if (E(ffi_list_custom_words)) check(p_ffi_list_custom_words() == NULL, "→ NULL");
    else if (E(ffi_free_string)) p_ffi_free_string(p_ffi_get_buffer());
    else if (E(ffi_free_candidate_list)) p_ffi_free_candidate_list(p_ffi_get_candidates());
    else if (E(ffi_set_config)) p_ffi_set_config(true, true, 0, 0, 5, false);
    else if (E(ffi_add_user_word)) p_ffi_add_user_word("xy", "自造");
    else if (E(ffi_save_user_dict)) check(p_ffi_save_user_dict(dict_path) == false, "→ false");
    else if (E(ffi_load_user_dict)) check(p_ffi_load_user_dict(dict_path) == false, "→ false");
    else {
        fprintf(stderr, "未知入口: %s\n", entry);
        return 2;
    }
#undef E

    /* panic 后：组合状态已重置（缓冲为空、中文模式），引擎仍可继续使用 */
    char *buf = p_ffi_get_buffer();
    check(buf != NULL && buf[0] == '\0', "panic 后缓冲应为空串");
    p_ffi_free_string(buf);
    check(p_ffi_get_mode() == 0, "panic 后应为中文模式");
    check(p_ffi_handle_key('a').action == FFI_ACTION_UPDATE_CANDIDATES, "panic 后 key a 正常");
    FfiCandidateList l = p_ffi_get_candidates();
    check(l.count > 0 && l.candidates != NULL, "panic 后候选非空");
    p_ffi_free_candidate_list(l);

    if (fd >= 0) {
        close(fd);
        unlink(dict_path);
    }
    if (failures) {
        fprintf(stderr, "FAIL %s（%d 项）\n", entry, failures);
        return 1;
    }
    printf("PASS %s\n", entry);
    return 0;
}
