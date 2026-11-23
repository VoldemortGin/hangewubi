// 对应 src/ffi.rs 的引擎语义部分（不含 cgo 导出）
package hangewubi

import (
	"bytes"
	"runtime"
	"strings"
)

// Session 对应 ffi.rs 里的全局引擎槽（ENGINE + INIT_KEY）。
// include/hangewubi.h 的每个导出函数（ffi_free_* 除外）都有一个同名语义的方法；
// 第二阶段 cgo 层只需做「C↔Go 类型转换 + 全局加锁 + recover 后调 ResetComposition」。
//
// 参数约定：
//   - C 字符串参数一律为 *string，nil 表示 NULL；非 nil 时传 C.GoString 的原始字节即可，
//     Session 内部按 Rust CStr::to_string_lossy 规则修正非法 UTF-8。
//   - 返回 C 字符串的方法返回 (string, bool)，false 表示返回 NULL；true 时字符串已按
//     Rust CString::new(..).unwrap_or_default() 处理（内含 NUL 时为空串），可直接 C.CString。
//
// Session 不加锁，非并发安全。
type Session struct {
	engine  *InputEngine
	initKey *sessionInitKey
}

// sessionInitKey 当前引擎的初始化参数及其返回的词条数，用于让相同参数的重复初始化幂等
type sessionInitKey struct {
	dictPath   string
	pinyinPath *string
	count      int64
}

// Result 对应 FfiResult：Text 仅在 Action == ActionCommit 时有意义（C 侧非 NULL），其余动作 C 侧为 NULL
type Result struct {
	Action ActionKind
	Text   string
}

// CandidateItem 对应 FfiCandidate（Text 已是输出形式：繁体开启时为繁体）
type CandidateItem struct {
	Text   string
	Code   string
	IsUser bool
}

// 默认码表路径：ffi_init / ffi_init_with_pinyin 的 dict_path 为 NULL 时使用
const defaultDictPath = "data/wubi86.txt"

// NewSession 创建未初始化的会话（等价于进程启动时 ENGINE = None）
func NewSession() *Session {
	return &Session{}
}

// Engine 返回当前引擎（未初始化为 nil），供测试 / 回放检查内部状态
func (s *Session) Engine() *InputEngine {
	return s.engine
}

var unhandledResult = Result{Action: ActionUnhandled}

func toResult(a EngineAction) Result {
	if a.Kind == ActionCommit {
		return Result{Action: ActionCommit, Text: cString(a.Text)}
	}
	return Result{Action: a.Kind}
}

// cString 对应 Rust CString::new(s).unwrap_or_default()：内含 NUL 字节时退化为空串
func cString(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		return ""
	}
	return s
}

// lossyUTF8 对应 Rust String::from_utf8_lossy / CStr::to_string_lossy：
// 每段「最长非法子序列」替换为一个 U+FFFD（与 Go 的逐字节替换不同）
func lossyUTF8(s string) string {
	var b strings.Builder
	valid := 0 // s[valid:i] 为尚未写出的合法区段
	i := 0
	for i < len(s) {
		c := s[i]
		if c < 0x80 {
			i++
			continue
		}
		width := 0
		switch {
		case c >= 0xC2 && c <= 0xDF:
			width = 2
		case c >= 0xE0 && c <= 0xEF:
			width = 3
		case c >= 0xF0 && c <= 0xF4:
			width = 4
		}
		n := 1 // 已确认属于本序列的字节数
		ok := width > 0
		if ok {
			lo, hi := byte(0x80), byte(0xBF)
			switch c {
			case 0xE0:
				lo = 0xA0
			case 0xED:
				hi = 0x9F
			case 0xF0:
				lo = 0x90
			case 0xF4:
				hi = 0x8F
			}
			for n < width {
				if i+n >= len(s) {
					ok = false
					break
				}
				nb := s[i+n]
				if n == 1 && (nb < lo || nb > hi) || n > 1 && (nb < 0x80 || nb > 0xBF) {
					ok = false
					break
				}
				n++
			}
		}
		if ok {
			i += width
			continue
		}
		b.WriteString(s[valid:i])
		b.WriteString("�")
		i += n
		valid = i
	}
	if valid == 0 {
		return s
	}
	b.WriteString(s[valid:])
	return b.String()
}

// pathComponents 近似 Rust Path::components：忽略重复分隔符、末尾分隔符与非开头的 "."
func pathComponents(p string) []string {
	isSep := func(r rune) bool { return r == '/' || (runtime.GOOS == "windows" && r == '\\') }
	var comps []string
	if p != "" && isSep(rune(p[0])) {
		comps = append(comps, "/")
	}
	for i, part := range strings.FieldsFunc(p, isSep) {
		if part == "." && (i > 0 || len(comps) > 0) {
			continue
		}
		comps = append(comps, part)
	}
	return comps
}

// samePath 对应 Rust PathBuf 的 == （按组件比较）
func samePath(a, b string) bool {
	ca, cb := pathComponents(a), pathComponents(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}

func sameOptPath(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return samePath(*a, *b)
}

func lossyPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := lossyUTF8(*p)
	return &v
}

// ResetComposition 对应 ffi_guard 捕获 panic 后的恢复：引擎已初始化时把组合状态清回干净的中文空闲态
func (s *Session) ResetComposition() {
	if s.engine != nil {
		s.engine.ResetInput()
	}
}

// Init 对应 ffi_init：等价于 InitWithPinyin(dictPath, nil)
func (s *Session) Init(dictPath *string) int64 {
	return s.InitWithPinyin(dictPath, nil)
}

// InitWithPinyin 对应 ffi_init_with_pinyin：返回加载的五笔词条数，失败返回 -1。
// dictPath 为 nil 时用 "data/wubi86.txt"；pinyinPath 为 nil 表示不加载拼音。
// 参数与上次成功初始化相同（路径按组件比较）且引擎在时直接返回上次词条数，不重建引擎、不丢用户词典。
// 码表加载失败时返回 -1 且保留原引擎；拼音文件加载失败静默降级为无拼音。
// 成功加载拼音时按 set_config(true, true, 0, 0, 5, true) 默认启用拼音混输。
func (s *Session) InitWithPinyin(dictPath, pinyinPath *string) int64 {
	req := NewInitRequest(dictPath, pinyinPath)
	if count, ok := s.ReusedInit(req); ok {
		return count
	}
	prepared := req.Prepare()
	if prepared == nil {
		return -1
	}
	return s.Install(prepared)
}

// InitRequest 是规范化后的初始化参数（对应 ffi.rs 里 CStr → PathBuf 的转换）。
// cgo 层按 ffi.rs 的加锁范围分步调用：ReusedInit 与 Install 在引擎锁内，Prepare（读文件）在锁外。
type InitRequest struct {
	dictPath   string
	pinyinPath *string
}

// PreparedInit 是已在锁外加载完毕、待装入会话的新引擎
type PreparedInit struct {
	engine *InputEngine
	key    sessionInitKey
}

// NewInitRequest 规范化 InitWithPinyin 的参数
func NewInitRequest(dictPath, pinyinPath *string) InitRequest {
	path := defaultDictPath
	if dictPath != nil {
		path = lossyUTF8(*dictPath)
	}
	return InitRequest{dictPath: path, pinyinPath: lossyPtr(pinyinPath)}
}

// ReusedInit 参数与上次成功初始化相同且引擎在时返回 (上次词条数, true)
func (s *Session) ReusedInit(r InitRequest) (int64, bool) {
	if k := s.initKey; k != nil && samePath(k.dictPath, r.dictPath) && sameOptPath(k.pinyinPath, r.pinyinPath) && s.engine != nil {
		return k.count, true
	}
	return 0, false
}

// Prepare 加载码表与拼音词典并构造新引擎（不触碰会话）；码表加载失败返回 nil
func (r InitRequest) Prepare() *PreparedInit {
	dict := NewDictEngine()
	count, err := dict.LoadFromFile(r.dictPath)
	if err != nil {
		return nil
	}
	engine := NewInputEngine(dict, NewUserDict(), DefaultConfig())

	// 加载拼音词典（如果提供了路径）
	if r.pinyinPath != nil {
		py := NewDictEngine()
		if _, err := py.LoadFromFile(*r.pinyinPath); err == nil {
			engine.SetPinyinDict(py)
			engine.SetConfig(true, true, 0, 0, 5, true) // 默认启用拼音混输
		}
	}
	return &PreparedInit{engine: engine, key: sessionInitKey{dictPath: r.dictPath, pinyinPath: r.pinyinPath, count: int64(count)}}
}

// Install 把 Prepare 构造的引擎装入会话，返回词条数
func (s *Session) Install(p *PreparedInit) int64 {
	s.engine = p.engine
	key := p.key
	s.initKey = &key
	return key.count
}

// HasPinyin 对应 ffi_has_pinyin：未初始化或初始化时无拼音文件均为 false
func (s *Session) HasPinyin() bool {
	return s.engine != nil && s.engine.HasPinyin()
}

// HandleKey 对应 ffi_handle_key：key 为 C char 按位重解释的字节；>=0x80 返回 Unhandled；
// 大写 ASCII 走 HandleUppercase，其余 ASCII（含数字、标点、控制字符）走 HandleKey
func (s *Session) HandleKey(key byte) Result {
	if key >= 0x80 || s.engine == nil {
		return unhandledResult
	}
	ch := rune(key)
	if ch >= 'A' && ch <= 'Z' {
		return toResult(s.engine.HandleUppercase(ch))
	}
	return toResult(s.engine.HandleKey(ch))
}

// HandleSpace 对应 ffi_handle_space：临时英文态先走 HandleSpaceForTempEnglish，否则 HandleSpace
func (s *Session) HandleSpace() Result {
	if s.engine == nil {
		return unhandledResult
	}
	if a, ok := s.engine.HandleSpaceForTempEnglish(); ok {
		return toResult(a)
	}
	return toResult(s.engine.HandleSpace())
}

// HandleNumber 对应 ffi_handle_number：num 为 0–255 原值透传给引擎（不做范围限制）
func (s *Session) HandleNumber(num uint8) Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleNumber(int(num)))
}

// HandleBackspace 对应 ffi_handle_backspace
func (s *Session) HandleBackspace() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleBackspace())
}

// HandleEscape 对应 ffi_handle_escape
func (s *Session) HandleEscape() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleEscape())
}

// HandleEnter 对应 ffi_handle_enter
func (s *Session) HandleEnter() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleEnter())
}

// HandlePunctuation 对应 ffi_handle_punctuation：ch 为 C char 按位重解释的字节；>=0x80 返回 Unhandled
func (s *Session) HandlePunctuation(ch byte) Result {
	if ch >= 0x80 || s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandlePunctuation(rune(ch)))
}

// HandleSemicolon 对应 ffi_handle_semicolon
func (s *Session) HandleSemicolon() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleSemicolon())
}

// HandleQuote 对应 ffi_handle_quote
func (s *Session) HandleQuote() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.HandleQuote())
}

// NextPage 对应 ffi_next_page
func (s *Session) NextPage() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.NextPage())
}

// PrevPage 对应 ffi_prev_page
func (s *Session) PrevPage() Result {
	if s.engine == nil {
		return unhandledResult
	}
	return toResult(s.engine.PrevPage())
}

// ToggleMode 对应 ffi_toggle_mode
func (s *Session) ToggleMode() {
	if s.engine != nil {
		s.engine.ToggleMode()
	}
}

// ToggleChinesePunct 对应 ffi_toggle_chinese_punct：返回新状态；未初始化返回 true
func (s *Session) ToggleChinesePunct() bool {
	if s.engine == nil {
		return true
	}
	return s.engine.ToggleChinesePunct()
}

// GetChinesePunct 对应 ffi_get_chinese_punct：未初始化返回 true
func (s *Session) GetChinesePunct() bool {
	if s.engine == nil {
		return true
	}
	return s.engine.ChinesePunct()
}

// SetChinesePunct 对应 ffi_set_chinese_punct
func (s *Session) SetChinesePunct(enabled bool) {
	if s.engine != nil {
		s.engine.SetChinesePunct(enabled)
	}
}

// ToggleFullWidth 对应 ffi_toggle_full_width：返回新状态；未初始化返回 false
func (s *Session) ToggleFullWidth() bool {
	return s.engine != nil && s.engine.ToggleFullWidth()
}

// GetFullWidth 对应 ffi_get_full_width：未初始化返回 false
func (s *Session) GetFullWidth() bool {
	return s.engine != nil && s.engine.FullWidth()
}

// ToggleTraditional 对应 ffi_toggle_traditional：返回新状态；未初始化返回 false
func (s *Session) ToggleTraditional() bool {
	return s.engine != nil && s.engine.ToggleTraditional()
}

// SetTraditional 对应 ffi_set_traditional
func (s *Session) SetTraditional(enabled bool) {
	if s.engine != nil {
		s.engine.SetTraditional(enabled)
	}
}

// GetTraditional 对应 ffi_get_traditional：未初始化返回 false
func (s *Session) GetTraditional() bool {
	return s.engine != nil && s.engine.Traditional()
}

// TakeBeep 对应 ffi_take_beep：取走并清除提示音标志；未初始化返回 false
func (s *Session) TakeBeep() bool {
	return s.engine != nil && s.engine.TakeBeep()
}

// GetMode 对应 ffi_get_mode：0=中文, 1=英文, 2=临时英文；未初始化返回 0
func (s *Session) GetMode() uint8 {
	if s.engine == nil {
		return 0
	}
	return uint8(s.engine.Mode())
}

// GetBuffer 对应 ffi_get_buffer：未初始化返回 ("", false) 即 NULL
func (s *Session) GetBuffer() (string, bool) {
	if s.engine == nil {
		return "", false
	}
	return cString(s.engine.Buffer()), true
}

// GetCandidates 对应 ffi_get_candidates：当前页候选（已转输出形式）；空切片对应 {NULL, 0}
func (s *Session) GetCandidates() []CandidateItem {
	if s.engine == nil {
		return nil
	}
	page := s.engine.Candidates()
	if len(page) == 0 {
		return nil
	}
	items := make([]CandidateItem, len(page))
	for i, c := range page {
		items[i] = CandidateItem{
			Text:   cString(s.engine.OutputText(c.Text)),
			Code:   cString(c.Code),
			IsUser: c.IsUser,
		}
	}
	return items
}

// GetCandidateHint 对应 ffi_get_candidate_hint：当前页第 index 个候选的编码提示；
// 无提示（空）、越界或未初始化返回 ("", false) 即 NULL
func (s *Session) GetCandidateHint(index uint) (string, bool) {
	if s.engine == nil {
		return "", false
	}
	page := s.engine.Candidates()
	if index >= uint(len(page)) || page[index].Hint == "" {
		return "", false
	}
	return cString(page[index].Hint), true
}

// SetCodeHint 对应 ffi_set_code_hint
func (s *Session) SetCodeHint(enabled bool) {
	if s.engine != nil {
		s.engine.SetCodeHint(enabled)
	}
}

// SetCommonCharsOnly 对应 ffi_set_common_chars_only
func (s *Session) SetCommonCharsOnly(enabled bool) {
	if s.engine != nil {
		s.engine.SetCommonCharsOnly(enabled)
	}
}

// SetAutoPhrase 对应 ffi_set_auto_phrase
func (s *Session) SetAutoPhrase(enabled bool) {
	if s.engine != nil {
		s.engine.SetAutoPhrase(enabled)
	}
}

// SetAssociation 对应 ffi_set_association
func (s *Session) SetAssociation(enabled bool) {
	if s.engine != nil {
		s.engine.SetAssociation(enabled)
	}
}

// IsAssociating 对应 ffi_is_associating：未初始化返回 false
func (s *Session) IsAssociating() bool {
	return s.engine != nil && s.engine.IsAssociating()
}

// BreakAutoPhrase 对应 ffi_break_auto_phrase
func (s *Session) BreakAutoPhrase() {
	if s.engine != nil {
		s.engine.BreakPhraseSeq()
	}
}

// PreviewWordCode 对应 ffi_preview_word_code：word 首尾空白忽略；
// 无法编码、word 为 nil 或未初始化返回 ("", false) 即 NULL
func (s *Session) PreviewWordCode(word *string) (string, bool) {
	if word == nil || s.engine == nil {
		return "", false
	}
	code, ok := s.engine.PreviewWordCode(strings.TrimSpace(lossyUTF8(*word)))
	if !ok {
		return "", false
	}
	return cString(code), true
}

// AddCustomWord 对应 ffi_add_custom_word（word 首尾空白忽略）：
// 0=成功；1=无法编码；2=已存在（码表已有该词或已有同码同词自造词）；-1=word 为 nil 或未初始化
func (s *Session) AddCustomWord(word *string) int32 {
	if word == nil || s.engine == nil {
		return -1
	}
	_, err := s.engine.AddCustomWord(strings.TrimSpace(lossyUTF8(*word)))
	switch err {
	case nil:
		return 0
	case ErrUnencodable:
		return 1
	default:
		return 2
	}
}

// RemoveCustomWord 对应 ffi_remove_custom_word（不 trim）：删除成功返回 true；
// 未找到、任一参数为 nil 或未初始化返回 false
func (s *Session) RemoveCustomWord(word, code *string) bool {
	if word == nil || code == nil || s.engine == nil {
		return false
	}
	return s.engine.RemoveCustomWord(lossyUTF8(*word), lossyUTF8(*code))
}

// ListCustomWords 对应 ffi_list_custom_words：与 Rust 逐字节相同的紧凑 JSON，
// 形如 `[{"code":"jfag","text":"晗戈"}]`（serde_json::Value 对象键按字典序，故 code 在前）；
// 无自造词为 `[]`；未初始化返回 ("", false) 即 NULL
func (s *Session) ListCustomWords() (string, bool) {
	if s.engine == nil {
		return "", false
	}
	var b bytes.Buffer
	b.WriteByte('[')
	for i, w := range s.engine.CustomWords() {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"code":`)
		writeJSONString(&b, w.Code)
		b.WriteString(`,"text":`)
		writeJSONString(&b, w.Text)
		b.WriteByte('}')
	}
	b.WriteByte(']')
	return cString(b.String()), true
}

// SetConfig 对应 ffi_set_config：candidateCount 由引擎钳制到 [1, 10]
func (s *Session) SetConfig(autoCommitUnique4, autoCommitFirst5 bool, enterKeyAction, emptyCodeAction, candidateCount uint8, pinyinMixedEnabled bool) {
	if s.engine != nil {
		s.engine.SetConfig(autoCommitUnique4, autoCommitFirst5, enterKeyAction, emptyCodeAction, int(candidateCount), pinyinMixedEnabled)
	}
}

// AddUserWord 对应 ffi_add_user_word：任一参数为 nil 时忽略（不 trim）
func (s *Session) AddUserWord(code, text *string) {
	if code == nil || text == nil || s.engine == nil {
		return
	}
	s.engine.AddUserWord(lossyUTF8(*code), lossyUTF8(*text))
}

// SaveUserDict 对应 ffi_save_user_dict：path 为 nil、未初始化或写盘失败返回 false
func (s *Session) SaveUserDict(path *string) bool {
	if path == nil {
		return false
	}
	return SaveUserDictSnapshot(s.UserDictSnapshot(), *path)
}

// UserDictSnapshot 深拷贝当前用户词典；未初始化返回 nil（cgo 层在锁内调用，写盘在锁外）
func (s *Session) UserDictSnapshot() *UserDict {
	if s.engine == nil {
		return nil
	}
	return s.engine.UserDict().Clone()
}

// SaveUserDictSnapshot 把快照写到 rawPath（C 字符串原始字节，内部按 to_string_lossy 修正）；
// 快照为 nil 或写盘失败返回 false
func SaveUserDictSnapshot(d *UserDict, rawPath string) bool {
	return d != nil && d.Save(lossyUTF8(rawPath)) == nil
}

// LoadUserDict 对应 ffi_load_user_dict：文件不存在或解析失败时退化为空词典；
// 引擎已初始化且 path 非 nil 返回 true
func (s *Session) LoadUserDict(path *string) bool {
	if path == nil {
		return false
	}
	return s.ApplyUserDict(ReadUserDictOrEmpty(*path))
}

// ReadUserDictOrEmpty 读取并解析 rawPath（C 字符串原始字节，内部按 to_string_lossy 修正）处的
// 用户词典文件，失败退化为空词典（cgo 层在锁外调用）
func ReadUserDictOrEmpty(rawPath string) *UserDict {
	loaded, err := LoadUserDict(lossyUTF8(rawPath))
	if err != nil {
		return NewUserDict()
	}
	return loaded
}

// ApplyUserDict 用 d 替换引擎的用户词典；未初始化返回 false
func (s *Session) ApplyUserDict(d *UserDict) bool {
	if s.engine == nil {
		return false
	}
	s.engine.SetUserDict(d)
	return true
}
