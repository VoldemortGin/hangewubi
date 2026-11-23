// Command cabi 把 go/hangewubi 导出为与 include/hangewubi.h 完全相同的 C 接口
// （go build -buildmode=c-shared），供没有 Rust 工具链的环境替换 libhangewubi.dylib。
//
// 本层只做 C↔Go 类型转换、全局加锁与 panic 隔离，逻辑全部委托给 hangewubi.Session。
// 加锁范围对应 src/ffi.rs：initMu ↔ INIT_KEY（贯穿整个初始化），engineMu ↔ ENGINE；
// 码表 / 拼音 / 用户词典的文件 IO 一律在 engineMu 之外完成。
//
// panic 隔离对应 ffi_guard：每个导出入口经 guard 包裹，recover 后尽力重置组合状态并返回
// 该入口在 Rust 版下的同一个安全默认值。
//
// 头文件：前言直接 #include 唯一契约头 hangewubi.h（结构体 / 枚举定义只来自它）。
// cgo 会把 //export 函数的声明写进 _cgo_export.h，参数里的 `const char *` 被写成 `char *`，
// 与契约头的原型冲突；因此 include 前用宏把这 8 个带 const 指针参数的函数名改掉，
// 其余函数的原型与 cgo 生成的声明逐一兼容，若导出签名与契约头不一致会直接编译失败。
package main

/*
#cgo CFLAGS: -I${SRCDIR}/../../include

#define ffi_init hgw_header_ffi_init
#define ffi_init_with_pinyin hgw_header_ffi_init_with_pinyin
#define ffi_preview_word_code hgw_header_ffi_preview_word_code
#define ffi_add_custom_word hgw_header_ffi_add_custom_word
#define ffi_remove_custom_word hgw_header_ffi_remove_custom_word
#define ffi_add_user_word hgw_header_ffi_add_user_word
#define ffi_save_user_dict hgw_header_ffi_save_user_dict
#define ffi_load_user_dict hgw_header_ffi_load_user_dict
#include "hangewubi.h"
#undef ffi_init
#undef ffi_init_with_pinyin
#undef ffi_preview_word_code
#undef ffi_add_custom_word
#undef ffi_remove_custom_word
#undef ffi_add_user_word
#undef ffi_save_user_dict
#undef ffi_load_user_dict
*/
import "C"

import (
	"sync"
	"unsafe"

	"github.com/VoldemortGin/hangewubi/go/hangewubi"
)

var (
	initMu   sync.Mutex // 对应 INIT_KEY：串行化并发初始化
	engineMu sync.Mutex // 对应 ENGINE
	sess     = hangewubi.NewSession()
)

func main() {}

// guard 对应 ffi_guard：f panic 时尽力重置组合状态并返回 def
func guard[T any](def T, f func() T) (ret T) {
	defer func() {
		if r := recover(); r != nil {
			resetAfterPanic()
			ret = def
		}
	}()
	return f()
}

// guardVoid 是无返回值入口的 guard
func guardVoid(f func()) {
	guard(struct{}{}, func() struct{} { f(); return struct{}{} })
}

// resetAfterPanic 拿锁重置组合状态；自身再 recover 一次，防止恢复路径二次 panic 逃逸
func resetAfterPanic() {
	defer func() { _ = recover() }()
	engineMu.Lock()
	defer engineMu.Unlock()
	sess.ResetComposition()
}

// locked 在 engineMu 内执行 f（对应 with_engine；未初始化的默认值由 Session 方法自行返回）
func locked[T any](name string, f func(*hangewubi.Session) T) T {
	engineMu.Lock()
	defer engineMu.Unlock()
	r := f(sess)
	testPanic(name)
	return r
}

func lockedVoid(name string, f func(*hangewubi.Session)) {
	locked(name, func(s *hangewubi.Session) struct{} { f(s); return struct{}{} })
}

// goStr 把宿主传入的 C 字符串复制为 Go 字符串（不留存指针）；NULL → nil
func goStr(p *C.char) *string {
	if p == nil {
		return nil
	}
	s := C.GoString(p)
	return &s
}

// cStr 把 (s, ok) 转为 C.malloc 分配的字符串，由宿主用 ffi_free_string 释放；!ok → NULL
func cStr(s string, ok bool) *C.char {
	if !ok {
		return nil
	}
	return C.CString(s)
}

func unhandled() C.FfiResult {
	return C.FfiResult{action: C.FFI_ACTION_UNHANDLED}
}

func toResult(r hangewubi.Result) C.FfiResult {
	switch r.Action {
	case hangewubi.ActionCommit:
		return C.FfiResult{action: C.FFI_ACTION_COMMIT, text: C.CString(r.Text)}
	case hangewubi.ActionUpdateCandidates:
		return C.FfiResult{action: C.FFI_ACTION_UPDATE_CANDIDATES}
	case hangewubi.ActionReset:
		return C.FfiResult{action: C.FFI_ACTION_RESET}
	default:
		return unhandled()
	}
}

// result 是返回 FfiResult 的入口的公共骨架
func result(name string, f func(*hangewubi.Session) hangewubi.Result) C.FfiResult {
	return guard(unhandled(), func() C.FfiResult {
		return toResult(locked(name, f))
	})
}

//export ffi_init
func ffi_init(dictPath *C.char) C.int64_t {
	return guard(C.int64_t(-1), func() C.int64_t {
		return initWithPinyin("ffi_init", dictPath, nil)
	})
}

//export ffi_init_with_pinyin
func ffi_init_with_pinyin(dictPath, pinyinDictPath *C.char) C.int64_t {
	return guard(C.int64_t(-1), func() C.int64_t {
		return initWithPinyin("ffi_init_with_pinyin", dictPath, pinyinDictPath)
	})
}

// initWithPinyin 持 initMu 贯穿整个初始化；读码表 / 拼音文件在 engineMu 之外
func initWithPinyin(name string, dictPath, pinyinDictPath *C.char) C.int64_t {
	req := hangewubi.NewInitRequest(goStr(dictPath), goStr(pinyinDictPath))
	initMu.Lock()
	defer initMu.Unlock()
	defer testPanic(name)
	reused, ok := func() (int64, bool) {
		engineMu.Lock()
		defer engineMu.Unlock()
		return sess.ReusedInit(req)
	}()
	if ok {
		return C.int64_t(reused)
	}
	prepared := req.Prepare()
	if prepared == nil {
		return -1
	}
	engineMu.Lock()
	defer engineMu.Unlock()
	return C.int64_t(sess.Install(prepared))
}

//export ffi_has_pinyin
func ffi_has_pinyin() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_has_pinyin", (*hangewubi.Session).HasPinyin))
	})
}

//export ffi_handle_key
func ffi_handle_key(key C.char) C.FfiResult {
	b := byte(key)
	return result("ffi_handle_key", func(s *hangewubi.Session) hangewubi.Result { return s.HandleKey(b) })
}

//export ffi_handle_space
func ffi_handle_space() C.FfiResult {
	return result("ffi_handle_space", (*hangewubi.Session).HandleSpace)
}

//export ffi_handle_number
func ffi_handle_number(num C.uint8_t) C.FfiResult {
	n := uint8(num)
	return result("ffi_handle_number", func(s *hangewubi.Session) hangewubi.Result { return s.HandleNumber(n) })
}

//export ffi_handle_backspace
func ffi_handle_backspace() C.FfiResult {
	return result("ffi_handle_backspace", (*hangewubi.Session).HandleBackspace)
}

//export ffi_handle_escape
func ffi_handle_escape() C.FfiResult {
	return result("ffi_handle_escape", (*hangewubi.Session).HandleEscape)
}

//export ffi_handle_enter
func ffi_handle_enter() C.FfiResult {
	return result("ffi_handle_enter", (*hangewubi.Session).HandleEnter)
}

//export ffi_handle_punctuation
func ffi_handle_punctuation(ch C.char) C.FfiResult {
	b := byte(ch)
	return result("ffi_handle_punctuation", func(s *hangewubi.Session) hangewubi.Result { return s.HandlePunctuation(b) })
}

//export ffi_handle_semicolon
func ffi_handle_semicolon() C.FfiResult {
	return result("ffi_handle_semicolon", (*hangewubi.Session).HandleSemicolon)
}

//export ffi_handle_quote
func ffi_handle_quote() C.FfiResult {
	return result("ffi_handle_quote", (*hangewubi.Session).HandleQuote)
}

//export ffi_next_page
func ffi_next_page() C.FfiResult {
	return result("ffi_next_page", (*hangewubi.Session).NextPage)
}

//export ffi_prev_page
func ffi_prev_page() C.FfiResult {
	return result("ffi_prev_page", (*hangewubi.Session).PrevPage)
}

//export ffi_toggle_mode
func ffi_toggle_mode() {
	guardVoid(func() { lockedVoid("ffi_toggle_mode", (*hangewubi.Session).ToggleMode) })
}

//export ffi_toggle_chinese_punct
func ffi_toggle_chinese_punct() C.bool {
	return guard(C.bool(true), func() C.bool {
		return C.bool(locked("ffi_toggle_chinese_punct", (*hangewubi.Session).ToggleChinesePunct))
	})
}

//export ffi_get_chinese_punct
func ffi_get_chinese_punct() C.bool {
	return guard(C.bool(true), func() C.bool {
		return C.bool(locked("ffi_get_chinese_punct", (*hangewubi.Session).GetChinesePunct))
	})
}

//export ffi_set_chinese_punct
func ffi_set_chinese_punct(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_chinese_punct", func(s *hangewubi.Session) { s.SetChinesePunct(v) })
	})
}

//export ffi_toggle_full_width
func ffi_toggle_full_width() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_toggle_full_width", (*hangewubi.Session).ToggleFullWidth))
	})
}

//export ffi_get_full_width
func ffi_get_full_width() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_get_full_width", (*hangewubi.Session).GetFullWidth))
	})
}

//export ffi_toggle_traditional
func ffi_toggle_traditional() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_toggle_traditional", (*hangewubi.Session).ToggleTraditional))
	})
}

//export ffi_set_traditional
func ffi_set_traditional(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_traditional", func(s *hangewubi.Session) { s.SetTraditional(v) })
	})
}

//export ffi_get_traditional
func ffi_get_traditional() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_get_traditional", (*hangewubi.Session).GetTraditional))
	})
}

//export ffi_take_beep
func ffi_take_beep() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_take_beep", (*hangewubi.Session).TakeBeep))
	})
}

//export ffi_get_mode
func ffi_get_mode() C.uint8_t {
	return guard(C.uint8_t(0), func() C.uint8_t {
		return C.uint8_t(locked("ffi_get_mode", (*hangewubi.Session).GetMode))
	})
}

// optString 是 (string, bool) 返回值在锁内外之间传递的载体
type optString struct {
	s  string
	ok bool
}

func lockedOptString(name string, f func(*hangewubi.Session) (string, bool)) *C.char {
	r := locked(name, func(s *hangewubi.Session) optString {
		v, ok := f(s)
		return optString{v, ok}
	})
	return cStr(r.s, r.ok)
}

//export ffi_get_buffer
func ffi_get_buffer() *C.char {
	return guard((*C.char)(nil), func() *C.char {
		return lockedOptString("ffi_get_buffer", (*hangewubi.Session).GetBuffer)
	})
}

//export ffi_get_candidates
func ffi_get_candidates() C.FfiCandidateList {
	return guard(C.FfiCandidateList{}, func() C.FfiCandidateList {
		items := locked("ffi_get_candidates", (*hangewubi.Session).GetCandidates)
		if len(items) == 0 {
			return C.FfiCandidateList{}
		}
		n := len(items)
		ptr := (*C.FfiCandidate)(C.malloc(C.size_t(n) * C.size_t(unsafe.Sizeof(C.FfiCandidate{}))))
		cands := unsafe.Slice(ptr, n)
		for i, it := range items {
			cands[i] = C.FfiCandidate{text: C.CString(it.Text), code: C.CString(it.Code), is_user: C.bool(it.IsUser)}
		}
		return C.FfiCandidateList{candidates: ptr, count: C.size_t(n)}
	})
}

//export ffi_get_candidate_hint
func ffi_get_candidate_hint(index C.size_t) *C.char {
	i := uint(index)
	return guard((*C.char)(nil), func() *C.char {
		return lockedOptString("ffi_get_candidate_hint", func(s *hangewubi.Session) (string, bool) {
			return s.GetCandidateHint(i)
		})
	})
}

//export ffi_set_code_hint
func ffi_set_code_hint(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_code_hint", func(s *hangewubi.Session) { s.SetCodeHint(v) })
	})
}

//export ffi_set_common_chars_only
func ffi_set_common_chars_only(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_common_chars_only", func(s *hangewubi.Session) { s.SetCommonCharsOnly(v) })
	})
}

//export ffi_set_auto_phrase
func ffi_set_auto_phrase(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_auto_phrase", func(s *hangewubi.Session) { s.SetAutoPhrase(v) })
	})
}

//export ffi_set_association
func ffi_set_association(enabled C.bool) {
	v := bool(enabled)
	guardVoid(func() {
		lockedVoid("ffi_set_association", func(s *hangewubi.Session) { s.SetAssociation(v) })
	})
}

//export ffi_is_associating
func ffi_is_associating() C.bool {
	return guard(C.bool(false), func() C.bool {
		return C.bool(locked("ffi_is_associating", (*hangewubi.Session).IsAssociating))
	})
}

//export ffi_break_auto_phrase
func ffi_break_auto_phrase() {
	guardVoid(func() { lockedVoid("ffi_break_auto_phrase", (*hangewubi.Session).BreakAutoPhrase) })
}

//export ffi_preview_word_code
func ffi_preview_word_code(word *C.char) *C.char {
	return guard((*C.char)(nil), func() *C.char {
		w := goStr(word)
		return lockedOptString("ffi_preview_word_code", func(s *hangewubi.Session) (string, bool) {
			return s.PreviewWordCode(w)
		})
	})
}

//export ffi_add_custom_word
func ffi_add_custom_word(word *C.char) C.int32_t {
	return guard(C.int32_t(-1), func() C.int32_t {
		w := goStr(word)
		return C.int32_t(locked("ffi_add_custom_word", func(s *hangewubi.Session) int32 { return s.AddCustomWord(w) }))
	})
}

//export ffi_remove_custom_word
func ffi_remove_custom_word(word, code *C.char) C.bool {
	return guard(C.bool(false), func() C.bool {
		w, c := goStr(word), goStr(code)
		return C.bool(locked("ffi_remove_custom_word", func(s *hangewubi.Session) bool { return s.RemoveCustomWord(w, c) }))
	})
}

//export ffi_list_custom_words
func ffi_list_custom_words() *C.char {
	return guard((*C.char)(nil), func() *C.char {
		return lockedOptString("ffi_list_custom_words", (*hangewubi.Session).ListCustomWords)
	})
}

//export ffi_free_string
func ffi_free_string(s *C.char) {
	guardVoid(func() {
		if s != nil {
			C.free(unsafe.Pointer(s))
		}
		testPanic("ffi_free_string")
	})
}

//export ffi_free_candidate_list
func ffi_free_candidate_list(list C.FfiCandidateList) {
	guardVoid(func() {
		if list.candidates != nil && list.count != 0 {
			for _, c := range unsafe.Slice(list.candidates, int(list.count)) {
				if c.text != nil {
					C.free(unsafe.Pointer(c.text))
				}
				if c.code != nil {
					C.free(unsafe.Pointer(c.code))
				}
			}
			C.free(unsafe.Pointer(list.candidates))
		}
		testPanic("ffi_free_candidate_list")
	})
}

//export ffi_set_config
func ffi_set_config(autoCommitUnique4, autoCommitFirst5 C.bool, enterKeyAction, emptyCodeAction, candidateCount C.uint8_t, pinyinMixedEnabled C.bool) {
	guardVoid(func() {
		lockedVoid("ffi_set_config", func(s *hangewubi.Session) {
			s.SetConfig(bool(autoCommitUnique4), bool(autoCommitFirst5), uint8(enterKeyAction),
				uint8(emptyCodeAction), uint8(candidateCount), bool(pinyinMixedEnabled))
		})
	})
}

//export ffi_add_user_word
func ffi_add_user_word(code, text *C.char) {
	guardVoid(func() {
		c, t := goStr(code), goStr(text)
		lockedVoid("ffi_add_user_word", func(s *hangewubi.Session) { s.AddUserWord(c, t) })
	})
}

// ffi_save_user_dict 锁内只取快照，序列化 + 写盘在锁外（对应 ffi.rs）
//
//export ffi_save_user_dict
func ffi_save_user_dict(path *C.char) C.bool {
	return guard(C.bool(false), func() C.bool {
		if path == nil {
			return false
		}
		p := C.GoString(path)
		snapshot := locked("ffi_save_user_dict", (*hangewubi.Session).UserDictSnapshot)
		return C.bool(hangewubi.SaveUserDictSnapshot(snapshot, p))
	})
}

// ffi_load_user_dict 读文件 + 解析在锁外，锁内只做替换（对应 ffi.rs）
//
//export ffi_load_user_dict
func ffi_load_user_dict(path *C.char) C.bool {
	return guard(C.bool(false), func() C.bool {
		if path == nil {
			return false
		}
		loaded := hangewubi.ReadUserDictOrEmpty(C.GoString(path))
		return C.bool(locked("ffi_load_user_dict", func(s *hangewubi.Session) bool { return s.ApplyUserDict(loaded) }))
	})
}
