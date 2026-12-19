// 对应 src/engine.rs
package hangewubi

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ==================== 排序权重层级 ====================
// 三层从低到高：码表词频(≤MaxDictWeight) < 精确匹配加成 < 用户词典加成。
// 换码表时超过 MaxDictWeight 的原始权重会在 dict.go 加载时被钳制到上限。

const (
	// MaxDictWeight 码表候选权重上限：加载时把超过此值的权重钳制到此
	MaxDictWeight uint32 = 4096
	// exactMatchBoost 精确匹配（编码长度 == 输入长度）权重加成
	exactMatchBoost uint32 = 5000
	// pinyinExactBoost 拼音精确匹配加成：低于五笔精确加成
	pinyinExactBoost uint32 = 1000
	// userDictBoost 用户词典权重加成：使用户候选恒排在任何码表候选之前
	userDictBoost uint32 = 50000

	// customWordWeight 自造词（手动 / 自动造词）入库初始权重，与手工添加用户词条一致
	customWordWeight uint32 = 500
	// autoPhraseCountCap 自动造词计数表条目上限：达到上限时整表清空重计
	autoPhraseCountCap = 1024
	// autoPhraseThreshold 自动造词：同一词组累计出现此次数时入库
	autoPhraseThreshold uint32 = 2
	// maxCandidates 最多存储的候选数（支持多页翻页）
	maxCandidates = 50
)

// 层级固化：编译期钉死"用户词典 > 精确匹配 > 码表词频"（不满足时常量为负，uint 转换编译失败）
const (
	_ = uint(exactMatchBoost - MaxDictWeight - 1)
	_ = uint(userDictBoost - exactMatchBoost - MaxDictWeight - 1)
	_ = uint(exactMatchBoost - pinyinExactBoost - 1)
)

// AddWordError 添加自造词失败原因
type AddWordError int

const (
	// ErrUnencodable 无法按词组规则编码（含非汉字 / 有字查不到编码 / 全码位数不足）
	ErrUnencodable AddWordError = iota + 1
	// ErrExists 码表里已有该词，或已有同码同词的自造词
	ErrExists
)

func (e AddWordError) Error() string {
	switch e {
	case ErrUnencodable:
		return "Unencodable"
	case ErrExists:
		return "Exists"
	}
	return fmt.Sprintf("AddWordError(%d)", int(e))
}

// Candidate 候选词
type Candidate struct {
	Code   string
	Text   string
	Weight uint32
	// IsUser 是否来自用户词典
	IsUser bool
	// OriginIndex 来源码表中的出现序（用于等权重时的确定性排序）
	OriginIndex int
	// Hint 编码提示：完整编码去掉已输入前缀后的剩余部分；精确匹配为空；
	// z 通配匹配出的候选给出其完整编码
	Hint string
}

// remainingCode 编码提示：精确匹配为空；通配候选给完整编码；前缀匹配给去掉已输入前缀后的剩余编码
func remainingCode(buffer, code string, wildcard bool) string {
	if code == buffer {
		return ""
	}
	if wildcard {
		return code
	}
	return strings.TrimPrefix(code, buffer)
}

// ActionKind 引擎动作类型（数值与 C 契约 FfiAction 一致）
type ActionKind int

const (
	// ActionCommit 提交文本到应用程序
	ActionCommit ActionKind = 0
	// ActionUpdateCandidates 更新候选列表（继续输入中）
	ActionUpdateCandidates ActionKind = 1
	// ActionReset 编码已清空
	ActionReset ActionKind = 2
	// ActionUnhandled 按键未被引擎处理，交给系统
	ActionUnhandled ActionKind = 3
)

// EngineAction 引擎处理按键后返回的动作；Text 仅 Kind == ActionCommit 时有意义
type EngineAction struct {
	Kind ActionKind
	Text string
}

// Commit 构造提交动作
func Commit(text string) EngineAction { return EngineAction{Kind: ActionCommit, Text: text} }

var (
	// UpdateCandidates 更新候选动作
	UpdateCandidates = EngineAction{Kind: ActionUpdateCandidates}
	// Reset 重置动作
	Reset = EngineAction{Kind: ActionReset}
	// Unhandled 未处理动作
	Unhandled = EngineAction{Kind: ActionUnhandled}
)

// String 与 Rust `{:?}` 输出一致，如 `Commit("中")` / `UpdateCandidates`
func (a EngineAction) String() string {
	switch a.Kind {
	case ActionCommit:
		return "Commit(" + rustDebugStr(a.Text) + ")"
	case ActionUpdateCandidates:
		return "UpdateCandidates"
	case ActionReset:
		return "Reset"
	case ActionUnhandled:
		return "Unhandled"
	}
	return fmt.Sprintf("ActionKind(%d)", int(a.Kind))
}

// rustDebugStr 近似 Rust str 的 Debug 格式：转义 \0 \t \r \n \\ \"，不可见字符写作 \u{hex}
func rustDebugStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case 0:
			b.WriteString(`\0`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			if unicode.IsGraphic(r) {
				b.WriteRune(r)
			} else {
				fmt.Fprintf(&b, `\u{%x}`, r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// InputMode 输入模式（数值与 ffi_get_mode 返回值一致）
type InputMode uint8

const (
	// ModeChinese 中文
	ModeChinese InputMode = 0
	// ModeEnglish 英文
	ModeEnglish InputMode = 1
	// ModeTempEnglish 临时英文模式（分号引导或大写字母触发，提交后自动回到中文）
	ModeTempEnglish InputMode = 2
)

// String 与 Rust `{:?}` 输出一致
func (m InputMode) String() string {
	switch m {
	case ModeChinese:
		return "Chinese"
	case ModeEnglish:
		return "English"
	case ModeTempEnglish:
		return "TempEnglish"
	}
	return fmt.Sprintf("InputMode(%d)", uint8(m))
}

// InputEngine 五笔输入引擎（非并发安全；调用方负责串行化）
type InputEngine struct {
	// 当前编码缓冲区
	buffer string
	// 当前候选列表（存储所有匹配结果，分页展示）
	candidates []Candidate
	// 逐码提示关闭过滤前的匹配数（四码唯一自动上屏据此判定，使开/关行为一致）
	matchCount int
	// 码表引擎
	dict *DictEngine
	// 拼音词典（可选，nil 即未加载）
	pinyinDict *DictEngine
	// 用户词典
	userDict *UserDict
	// 配置
	config Config
	// 输入模式
	mode InputMode
	// 标点转换器
	punctuation *PunctuationConverter
	// 临时英文缓冲区（分号引导模式使用）
	tempEnglishBuffer string
	// 当前临时英文是否由空码自动转入（退格回到有码前缀时据此回到五笔）
	emptyCodeEnglish bool
	// 当前页码（从 0 开始）
	currentPage int
	// 紧挨着的上一个按键是否为直接上屏的数字（无编码时的数字键）；
	// 用于让数字后的 `.` 保持半角小数点。任何其他按键都会清除它。
	afterDigit bool
	// 最近一次按键是否因空码被拒绝且配置要求提示音；由宿主经 TakeBeep 取走
	beepPending bool
	// 全角状态：为 true 时，原本以半角 ASCII 输出的内容改为全角
	fullWidth bool
	// 繁体输出：为 true 时候选显示与上屏文本按字简→繁转换（内部候选/学习仍为简体）
	traditional bool
	// 自动造词：最近连续逐字上屏的单个汉字（最多 4 个，任何打断即清空）
	phraseSeq []string
	// 自动造词：码表外 2–4 字词组的出现计数（仅内存，不持久化）
	phraseCounts map[string]uint32
	// 词语联想：处于联想态时为触发联想的完整上屏文本（简体）；nil 即不在联想态
	assocText *string
}

// NewInputEngine 创建引擎；userDict 为 nil 时使用空用户词典
func NewInputEngine(dict *DictEngine, userDict *UserDict, config Config) *InputEngine {
	if userDict == nil {
		userDict = NewUserDict()
	}
	return &InputEngine{
		dict:         dict,
		userDict:     userDict,
		config:       config,
		mode:         ModeChinese,
		punctuation:  NewPunctuationConverter(),
		phraseCounts: map[string]uint32{},
	}
}

// popRune 去掉末尾一个字符（对应 Rust String::pop）
func popRune(s string) string {
	if s == "" {
		return s
	}
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// isASCIIGraphic 对应 Rust char::is_ascii_graphic（U+0021–U+007E）
func isASCIIGraphic(c rune) bool { return c >= '!' && c <= '~' }

// ToggleChinesePunct 切换中/英文标点，返回新状态（true=中文标点）
func (e *InputEngine) ToggleChinesePunct() bool {
	e.punctuation.Enabled = !e.punctuation.Enabled
	return e.punctuation.Enabled
}

// SetChinesePunct 设置中/英文标点（true=中文标点）
func (e *InputEngine) SetChinesePunct(enabled bool) { e.punctuation.Enabled = enabled }

// ChinesePunct 当前是否中文标点
func (e *InputEngine) ChinesePunct() bool { return e.punctuation.Enabled }

// ToggleFullWidth 切换全角/半角，返回新状态（true=全角）
func (e *InputEngine) ToggleFullWidth() bool {
	e.fullWidth = !e.fullWidth
	return e.fullWidth
}

// FullWidth 当前是否全角
func (e *InputEngine) FullWidth() bool { return e.fullWidth }

// ToggleTraditional 切换繁体输出，返回新状态（true=繁体）
func (e *InputEngine) ToggleTraditional() bool {
	e.traditional = !e.traditional
	return e.traditional
}

// SetTraditional 设置繁体输出
func (e *InputEngine) SetTraditional(enabled bool) { e.traditional = enabled }

// Traditional 当前是否繁体输出
func (e *InputEngine) Traditional() bool { return e.traditional }

// OutputText 候选文本的输出形式（显示 / 上屏）：繁体输出开启时简→繁，否则原样
func (e *InputEngine) OutputText(s string) string {
	if e.traditional {
		return ToTraditional(s)
	}
	return s
}

// width 全角状态下把半角 ASCII 转全角，半角状态原样返回
func (e *InputEngine) width(s string) string {
	if e.fullWidth {
		return ToFullWidth(s)
	}
	return s
}

// punctText 标点输出文本：中文标点按映射转换，英文标点原样半角；全角状态下再转全角。
// 无需处理的字符返回 false
func (e *InputEngine) punctText(ch rune) (string, bool) {
	var text string
	var ok bool
	if e.punctuation.Enabled {
		text, ok = e.punctuation.Convert(ch)
	} else if IsPunctuation(ch) {
		text, ok = string(ch), true
	}
	if !ok && e.fullWidth && isASCIIGraphic(ch) {
		text, ok = string(ch), true
	}
	if !ok {
		return "", false
	}
	return e.width(text), true
}

// trailingPunct 顶字上屏后附带的标点：英文标点状态下，标点集合外的 ASCII 符号（` | /）也要带上
func (e *InputEngine) trailingPunct(ch rune) (string, bool) {
	if t, ok := e.punctText(ch); ok {
		return t, true
	}
	if !e.punctuation.Enabled && isASCIIGraphic(ch) {
		return string(ch), true
	}
	return "", false
}

// TakeBeep 取走并清除「空码拒绝需提示音」标志
func (e *InputEngine) TakeBeep() bool {
	b := e.beepPending
	e.beepPending = false
	return b
}

// SetPinyinDict 设置拼音词典
func (e *InputEngine) SetPinyinDict(pinyinDict *DictEngine) { e.pinyinDict = pinyinDict }

// HasPinyin 拼音词典是否已加载
func (e *InputEngine) HasPinyin() bool { return e.pinyinDict != nil }

// Buffer 获取当前编码
func (e *InputEngine) Buffer() string { return e.buffer }

// Candidates 获取当前页候选列表（返回内部切片的视图，调用方不得修改）
func (e *InputEngine) Candidates() []Candidate {
	pageSize := e.config.CandidateCount
	start := e.currentPage * pageSize
	if start >= len(e.candidates) {
		return nil
	}
	end := min(start+pageSize, len(e.candidates))
	return e.candidates[start:end]
}

// Mode 获取当前输入模式
func (e *InputEngine) Mode() InputMode { return e.mode }

// ToggleMode 切换中英文模式
func (e *InputEngine) ToggleMode() {
	e.afterDigit = false
	e.BreakPhraseSeq()
	if e.mode == ModeChinese {
		e.mode = ModeEnglish
	} else {
		e.mode = ModeChinese
	}
	e.reset()
}

// HandleKey 处理字母按键输入
func (e *InputEngine) HandleKey(key rune) EngineAction {
	e.afterDigit = false
	e.beepPending = false
	e.cancelAssociation()
	// 英文模式直接输出
	if e.mode == ModeEnglish {
		e.BreakPhraseSeq()
		return Commit(e.width(string(key)))
	}

	// 临时英文模式：累积到缓冲区
	if e.mode == ModeTempEnglish {
		e.BreakPhraseSeq()
		e.tempEnglishBuffer += string(key)
		e.buffer = e.tempEnglishBuffer
		return UpdateCandidates
	}

	// 只接受 a-y（五笔有效键）和 z（万能键）
	if key < 'a' || key > 'z' {
		e.BreakPhraseSeq()
		return Unhandled
	}

	// 拼音混输模式下，编码可能超过4码，放宽自动上屏限制
	// 临时拼音（首码 z 后接拼音反查）同样不受 4 码限制，且不受混输开关控制
	pinyinActive := (e.config.PinyinMixedEnabled && e.pinyinDict != nil) ||
		(e.pinyinDict != nil && (strings.HasPrefix(e.buffer, "z") || (e.buffer == "" && key == 'z')))

	// 满码守卫：五笔全码=4，缓冲区已满时再敲字母不得增长成“>4 码零候选”死状态。
	if !pinyinActive && len(e.buffer) >= 4 {
		if e.config.AutoCommitFirstFive && len(e.candidates) > 0 {
			// 第五码顶字：顶当前页首选（与 HandleSpace 一致）、新键起新字
			index := min(e.currentPage*e.config.CandidateCount, len(e.candidates)-1)
			text := e.candidates[index].Text
			code := e.candidates[index].Code
			e.userDict.Boost(code, text)
			e.noteCommit(text)
			e.reset()
			e.buffer += string(key)
			e.updateCandidates()
			return Commit(e.OutputText(text))
		}
		// 顶字关闭：拒绝增长，缓冲区与候选保持不变，吞掉该键（不透传给宿主），等待退格修正。
		return UpdateCandidates
	}

	e.buffer += string(key)
	e.updateCandidates()

	// 四码唯一自动上屏（拼音混输时跳过，因为用户可能在输入拼音）
	if !pinyinActive &&
		e.config.AutoCommitOnUniqueFour &&
		len(e.buffer) == 4 &&
		len(e.candidates) == 1 &&
		e.matchCount == 1 {
		text := e.candidates[0].Text
		code := e.candidates[0].Code
		e.userDict.Boost(code, text)
		e.noteCommit(text)
		e.reset()
		e.startAssociation(text)
		return Commit(e.OutputText(text))
	}

	// 空码处理（拼音混输时跳过）
	// 空码 = 码表/用户词典里没有任何以当前编码为前缀的条目；与候选显示（逐码提示开关）解耦
	if !pinyinActive && len(e.candidates) == 0 && !e.codeExists() {
		// 万能键通配只做等长匹配、不含前缀，未满四码的含 z 编码继续敲仍可能出字，不转英文
		wildcardPending := e.config.WildcardZEnabled &&
			len(e.buffer) < 4 &&
			strings.Contains(e.buffer, "z")
		if e.config.EmptyCodeAction == 0 && !wildcardPending {
			// 转临时英文：整个缓冲（含新字母）转为临时英文缓冲，空格/回车作为英文上屏
			e.BreakPhraseSeq()
			e.mode = ModeTempEnglish
			e.emptyCodeEnglish = true
			e.tempEnglishBuffer = e.buffer
			return UpdateCandidates
		}
		if len(e.buffer) == 4 {
			// 提示音 / 不处理：拒绝该键，回退最后一码（选项 1 置位，宿主经 TakeBeep 取走后发声）
			e.beepPending = e.config.EmptyCodeAction == 1
			e.buffer = popRune(e.buffer)
			e.updateCandidates()
			return UpdateCandidates
		}
	}

	return UpdateCandidates
}

// HandleSpace 空格键：选择当前页第一个候选
func (e *InputEngine) HandleSpace() EngineAction {
	e.afterDigit = false
	e.cancelAssociation()
	if e.buffer == "" {
		e.BreakPhraseSeq()
		if e.fullWidth {
			return Commit(e.width(" "))
		}
		return Unhandled
	}
	// 有码零候选：吞掉空格（不透传成空格上屏），保留缓冲区供退格修正
	if len(e.candidates) == 0 {
		return UpdateCandidates
	}
	return e.selectCandidate(e.currentPage * e.config.CandidateCount)
}

// HandleNumber 数字键选择候选 (1-9)
func (e *InputEngine) HandleNumber(num int) EngineAction {
	e.afterDigit = false
	// 联想态：选当前页第 num 个联想词；页内无此序号则取消联想，数字按无编码处理
	if e.IsAssociating() {
		if num >= 1 && num <= e.config.CandidateCount {
			index := e.currentPage*e.config.CandidateCount + (num - 1)
			if index < len(e.candidates) {
				return e.selectAssociation(index)
			}
		}
		e.cancelAssociation()
	}
	// 临时英文态：数字是英文内容，追加进缓冲
	if e.mode == ModeTempEnglish {
		return e.HandleKey(rune('0' + num%10))
	}
	if e.buffer == "" {
		e.BreakPhraseSeq()
		// 无编码：数字由宿主直接上屏，记下“上一键是数字”
		e.afterDigit = e.mode == ModeChinese
		if e.fullWidth {
			return Commit(e.width(fmt.Sprint(num)))
		}
		return Unhandled
	}
	if num == 0 {
		e.BreakPhraseSeq()
		return Unhandled
	}
	// 有码零候选：吞掉数字键，保留缓冲区供退格修正
	if len(e.candidates) == 0 {
		return UpdateCandidates
	}
	// 序号超出当前页显示数：与“该序号无候选”一致，不得越页选到下一页
	if num > e.config.CandidateCount {
		e.BreakPhraseSeq()
		return Unhandled
	}
	return e.selectCandidate(e.currentPage*e.config.CandidateCount + (num - 1))
}

// selectCandidate 选择候选词
func (e *InputEngine) selectCandidate(index int) EngineAction {
	if index >= len(e.candidates) {
		return Unhandled
	}
	candidate := e.candidates[index]
	// 临时拼音的编码是拼音串，不得写进五笔用户词典；也不参与自动造词、不触发联想
	tempPinyin := e.isTempPinyin()
	if !tempPinyin {
		e.userDict.Boost(candidate.Code, candidate.Text)
		e.noteCommit(candidate.Text)
	} else {
		e.BreakPhraseSeq()
	}
	e.reset()
	if !tempPinyin {
		e.startAssociation(candidate.Text)
	}
	return Commit(e.OutputText(candidate.Text))
}

// HandleBackspace 删除末位编码
func (e *InputEngine) HandleBackspace() EngineAction {
	e.afterDigit = false
	e.BreakPhraseSeq()
	e.cancelAssociation()
	if e.mode == ModeTempEnglish {
		if e.tempEnglishBuffer == "" {
			e.mode = ModeChinese
			e.reset()
			return Reset
		}
		e.tempEnglishBuffer = popRune(e.tempEnglishBuffer)
		if e.tempEnglishBuffer == "" {
			e.mode = ModeChinese
			e.reset()
			return Reset
		}
		e.buffer = e.tempEnglishBuffer
		// 空码自动转入的临时英文：退格回到有码前缀时回到五笔并恢复候选
		if e.emptyCodeEnglish && isASCIILower(e.buffer) && e.codeExists() {
			e.mode = ModeChinese
			e.tempEnglishBuffer = ""
			e.emptyCodeEnglish = false
			e.updateCandidates()
		}
		return UpdateCandidates
	}

	if e.buffer == "" {
		return Unhandled
	}

	e.buffer = popRune(e.buffer)
	if e.buffer == "" {
		e.candidates = e.candidates[:0]
		return Reset
	}

	e.updateCandidates()
	return UpdateCandidates
}

// HandleEscape 清空编码
func (e *InputEngine) HandleEscape() EngineAction {
	e.afterDigit = false
	e.BreakPhraseSeq()
	// 联想态：只取消联想并吞掉该键
	if e.cancelAssociation() {
		return Reset
	}
	if e.mode == ModeTempEnglish {
		e.mode = ModeChinese
		e.reset()
		return Reset
	}
	if e.buffer == "" {
		return Unhandled
	}
	e.reset()
	return Reset
}

// HandleEnter 提交编码原文 / 临时英文提交
func (e *InputEngine) HandleEnter() EngineAction {
	e.afterDigit = false
	e.BreakPhraseSeq()
	e.cancelAssociation()
	if e.mode == ModeTempEnglish {
		if e.tempEnglishBuffer == "" {
			e.mode = ModeChinese
			e.reset()
			return Reset
		}
		text := e.width(e.tempEnglishBuffer)
		e.mode = ModeChinese
		e.reset()
		return Commit(text)
	}

	if e.buffer == "" {
		return Unhandled
	}
	switch e.config.EnterKeyAction {
	case 0:
		// 输出编码原文
		text := e.buffer
		e.reset()
		return Commit(text)
	case 1:
		// 清除编码
		e.reset()
		return Reset
	default:
		// 不处理
		return Unhandled
	}
}

// HandleSpaceForTempEnglish 空格键：临时英文模式下提交并回到中文；非临时英文模式返回 false
func (e *InputEngine) HandleSpaceForTempEnglish() (EngineAction, bool) {
	e.afterDigit = false
	if e.mode != ModeTempEnglish {
		return EngineAction{}, false
	}
	e.BreakPhraseSeq()
	if e.tempEnglishBuffer == "" {
		return Unhandled, true
	}
	text := e.width(e.tempEnglishBuffer)
	e.mode = ModeChinese
	e.reset()
	return Commit(text), true
}

// HandlePunctuation 处理标点符号
func (e *InputEngine) HandlePunctuation(ch rune) EngineAction {
	afterDigit := e.afterDigit
	e.afterDigit = false
	e.cancelAssociation()
	// 临时英文态：标点以英文半角原样追加进缓冲
	if e.mode == ModeTempEnglish {
		return e.HandleKey(ch)
	}
	// 先提交编码缓冲区中的内容（如果有）
	if e.buffer != "" && e.mode == ModeChinese {
		// 有候选时，自动选中当前页第一个候选
		pageFirst := e.currentPage * e.config.CandidateCount
		if pageFirst < len(e.candidates) {
			candidate := e.candidates[pageFirst]
			if !e.isTempPinyin() {
				e.userDict.Boost(candidate.Code, candidate.Text)
				e.noteCommit(candidate.Text)
			}
			// 顶字上屏的字计入序列后，标点本身即打断
			e.BreakPhraseSeq()
			committed := e.OutputText(candidate.Text)
			e.reset()
			// 然后转换标点
			if punct, ok := e.trailingPunct(ch); ok {
				return Commit(committed + punct)
			}
			return Commit(committed)
		}
		// 有码但零候选：先清空脏码，再上屏标点，避免残留
		e.BreakPhraseSeq()
		e.reset()
		if punct, ok := e.trailingPunct(ch); ok {
			return Commit(punct)
		}
		return Reset
	}

	// 无编码时的标点（含英文模式）均为打断
	e.BreakPhraseSeq()
	if e.mode == ModeEnglish {
		return Commit(e.width(string(ch)))
	}

	// 数字后紧接 `.`：保持半角小数点（3.14 / 192.168.1.1）
	if ch == '.' && afterDigit && e.punctuation.Enabled {
		return Commit(e.width("."))
	}

	// 中文模式下转换标点
	if punct, ok := e.punctText(ch); ok {
		return Commit(punct)
	}
	return Unhandled
}

// HandleSemicolon 分号键：编码非空时选第二候选，否则引导临时英文模式
func (e *InputEngine) HandleSemicolon() EngineAction {
	e.afterDigit = false
	e.cancelAssociation()
	if e.mode == ModeEnglish {
		e.BreakPhraseSeq()
		return Commit(e.width(";"))
	}

	// 如果编码缓冲区中有内容，选择当前页第二个候选
	if e.buffer != "" {
		index := e.currentPage*e.config.CandidateCount + 1
		if index < len(e.candidates) {
			return e.selectCandidate(index)
		}
		// 候选不足 2 个，按标点处理
		return e.HandlePunctuation(';')
	}

	// 英文标点状态：无编码时 `;` 就是半角分号，不引导临时英文
	if !e.punctuation.Enabled {
		return e.HandlePunctuation(';')
	}

	// 进入临时英文模式
	e.BreakPhraseSeq()
	e.mode = ModeTempEnglish
	e.tempEnglishBuffer = ""
	e.buffer = ""
	return UpdateCandidates
}

// HandleQuote 单引号键：编码非空时选第三候选
func (e *InputEngine) HandleQuote() EngineAction {
	e.afterDigit = false
	e.cancelAssociation()
	if e.mode == ModeEnglish {
		e.BreakPhraseSeq()
		return Commit(e.width("'"))
	}

	if e.mode == ModeTempEnglish {
		return e.HandlePunctuation('\'')
	}

	if e.buffer != "" {
		index := e.currentPage*e.config.CandidateCount + 2
		if index < len(e.candidates) {
			return e.selectCandidate(index)
		}
		// 英文标点状态：候选不足时 `'` 按半角标点输出
		if !e.punctuation.Enabled {
			return e.HandlePunctuation('\'')
		}
		// 候选不足 3 个，不处理
		e.BreakPhraseSeq()
		return Unhandled
	}

	// 缓冲区为空，作为标点处理
	return e.HandlePunctuation('\'')
}

// NextPage 下一页
func (e *InputEngine) NextPage() EngineAction {
	e.afterDigit = false
	nextStart := (e.currentPage + 1) * e.config.CandidateCount
	if nextStart < len(e.candidates) {
		e.currentPage++
		return UpdateCandidates
	}
	// 联想态翻到头：取消联想，该键交还按普通键处理
	e.cancelAssociation()
	return Unhandled
}

// PrevPage 上一页
func (e *InputEngine) PrevPage() EngineAction {
	e.afterDigit = false
	if e.currentPage > 0 {
		e.currentPage--
		return UpdateCandidates
	}
	e.cancelAssociation()
	return Unhandled
}

// HandleUppercase 处理大写字母：进入临时英文模式（首字母大写）
func (e *InputEngine) HandleUppercase(ch rune) EngineAction {
	e.afterDigit = false
	e.cancelAssociation()
	e.BreakPhraseSeq()
	if e.mode == ModeEnglish {
		return Commit(e.width(string(ch)))
	}

	if e.mode == ModeTempEnglish {
		e.tempEnglishBuffer += string(ch)
		e.buffer = e.tempEnglishBuffer
		return UpdateCandidates
	}

	// 进入临时英文模式；在途编码保留，连同大写字母一起转为英文缓冲
	e.mode = ModeTempEnglish
	e.tempEnglishBuffer = e.buffer + string(ch)
	e.candidates = e.candidates[:0]
	e.currentPage = 0
	e.buffer = e.tempEnglishBuffer
	return UpdateCandidates
}

// reset 重置状态
func (e *InputEngine) reset() {
	e.buffer = ""
	e.candidates = e.candidates[:0]
	e.tempEnglishBuffer = ""
	e.emptyCodeEnglish = false
	e.currentPage = 0
	e.assocText = nil
}

// isASCIILower s 的每个字节是否都是 ASCII 小写字母（对应 Rust 的 bytes().all(is_ascii_lowercase)）
func isASCIILower(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

// IsAssociating 是否处于词语联想态（缓冲为空、候选为联想词后续部分）
func (e *InputEngine) IsAssociating() bool { return e.assocText != nil }

// cancelAssociation 取消联想（回到无编码空闲态），返回此前是否处于联想态；不在联想态时无任何副作用
func (e *InputEngine) cancelAssociation() bool {
	was := e.IsAssociating()
	if was {
		e.reset()
	}
	return was
}

// startAssociation 五笔上屏后尝试进入联想态：开关开启、中文模式、文本全为汉字，且码表/自造词中
// 有以该文本开头的更长词条时，候选置为这些词的后续部分（权重降序、去重）
func (e *InputEngine) startAssociation(text string) {
	if !e.config.Association || e.mode != ModeChinese || text == "" || !allHan(text) {
		return
	}
	base := e.dict.EntryCount()
	var list []Candidate
	add := func(word string, weight uint32, isUser bool, origin int) {
		if e.config.CommonCharsOnly && !IsGB2312Text(word) {
			return
		}
		list = append(list, Candidate{
			Text:        word[len(text):],
			Weight:      weight,
			IsUser:      isUser,
			OriginIndex: origin,
		})
	}
	for _, d := range e.dict.WordsWithPrefix(text) {
		add(d.Text, d.Weight, false, d.OriginIndex)
	}
	for i, u := range e.userDict.CustomWithTextPrefix(text) {
		add(u.Text, min(u.Weight, MaxDictWeight), true, base+i)
	}
	slices.SortStableFunc(list, func(a, b Candidate) int {
		if a.Weight != b.Weight {
			if a.Weight > b.Weight {
				return -1
			}
			return 1
		}
		return a.OriginIndex - b.OriginIndex
	})
	seen := make(map[string]struct{})
	kept := list[:0]
	for _, c := range list {
		if _, ok := seen[c.Text]; ok {
			continue
		}
		seen[c.Text] = struct{}{}
		kept = append(kept, c)
	}
	if len(kept) > maxCandidates {
		kept = kept[:maxCandidates]
	}
	if len(kept) > 0 {
		e.candidates = kept
		e.currentPage = 0
		t := text
		e.assocText = &t
	}
}

// selectAssociation 选中联想词：上屏其后续部分，并以拼成的完整词继续联想。
// 联想词无编码可学，也不计入自动造词序列（打断）
func (e *InputEngine) selectAssociation(index int) EngineAction {
	prefix := ""
	if e.assocText != nil {
		prefix = *e.assocText
	}
	suffix := e.candidates[index].Text
	full := prefix + suffix
	e.BreakPhraseSeq()
	e.reset()
	e.startAssociation(full)
	return Commit(e.OutputText(suffix))
}

// isTempPinyin 是否处于临时拼音：缓冲首码为 z 且已加载拼音词典（无拼音词典时 z 仍按万能键处理）
func (e *InputEngine) isTempPinyin() bool {
	return e.pinyinDict != nil && strings.HasPrefix(e.buffer, "z")
}

// sortCandidates 确定性多级稳定排序：权重降序 → 编码长度升序 → origin_index 升序
func sortCandidates(list []Candidate) {
	slices.SortStableFunc(list, func(a, b Candidate) int {
		if a.Weight != b.Weight {
			if a.Weight > b.Weight {
				return -1
			}
			return 1
		}
		if len(a.Code) != len(b.Code) {
			return len(a.Code) - len(b.Code)
		}
		return a.OriginIndex - b.OriginIndex
	})
}

// updateTempPinyinCandidates 临时拼音候选：z 之后的字母按拼音查字，hint 为该字的最短五笔编码；
// 不受逐码提示开关影响
func (e *InputEngine) updateTempPinyinCandidates() {
	if e.pinyinDict == nil {
		return
	}
	pinyin := e.buffer[1:]
	if pinyin == "" {
		return
	}
	for _, entry := range e.pinyinDict.Lookup(pinyin, false, maxCandidates) {
		if e.config.CommonCharsOnly && !IsGB2312Text(entry.Text) {
			continue
		}
		dup := false
		for i := range e.candidates {
			if e.candidates[i].Text == entry.Text {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		boost := uint32(0)
		if len(entry.Code) == len(pinyin) {
			boost = pinyinExactBoost
		}
		hint, _ := e.dict.ShortestCodeOf(entry.Text)
		e.candidates = append(e.candidates, Candidate{
			Code:        entry.Code,
			Text:        entry.Text,
			Weight:      entry.Weight + boost,
			OriginIndex: entry.OriginIndex,
			Hint:        hint,
		})
	}
	e.matchCount = len(e.candidates)
	sortCandidates(e.candidates)
}

// codeExists 码表（含 z 通配口径）、用户词典（精确）或自造词（前缀）里是否存在以当前编码为前缀的条目。
// 与逐码提示开关无关：开启时等价于“未过滤的候选列表非空”。
func (e *InputEngine) codeExists() bool {
	return e.buffer != "" &&
		(len(e.userDict.Lookup(e.buffer)) > 0 ||
			e.userDict.HasCustomPrefix(e.buffer) ||
			e.dict.HasPrefix(e.buffer, e.config.WildcardZEnabled))
}

// updateCandidates 更新候选列表
func (e *InputEngine) updateCandidates() {
	e.candidates = e.candidates[:0]
	e.matchCount = 0
	e.currentPage = 0

	if e.buffer == "" {
		return
	}

	if e.isTempPinyin() {
		e.updateTempPinyinCandidates()
		return
	}

	// 先查用户词典
	for i, u := range e.userDict.Lookup(e.buffer) {
		e.candidates = append(e.candidates, Candidate{
			Code:        u.Code,
			Text:        u.Text,
			Weight:      u.Weight + userDictBoost, // 用户词典权重加成（始终优先）
			IsUser:      true,
			OriginIndex: i,
		})
	}

	// 自造词像码表词条一样参与前缀匹配补充：不加用户词典加成，权重钳到码表上限，
	// 保证排在精确匹配之后（通配模式只做等长匹配，不补充）
	wildcardMode := e.config.WildcardZEnabled && strings.Contains(e.buffer, "z")
	if !wildcardMode {
		for i, u := range e.userDict.CustomLongerThan(e.buffer) {
			e.candidates = append(e.candidates, Candidate{
				Code:        u.Code,
				Text:        u.Text,
				Weight:      min(u.Weight, MaxDictWeight),
				IsUser:      true,
				OriginIndex: i,
				Hint:        remainingCode(e.buffer, u.Code, false),
			})
		}
	}

	// 再查主码表（五笔）
	bufferLen := len(e.buffer)
	for _, entry := range e.dict.Lookup(e.buffer, e.config.WildcardZEnabled, maxCandidates) {
		// 避免与用户词典重复
		dup := false
		for i := range e.candidates {
			if e.candidates[i].Text == entry.Text && e.candidates[i].Code == entry.Code {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		// 精确匹配（编码长度 == 输入长度）获得权重加成
		boost := uint32(0)
		if len(entry.Code) == bufferLen {
			boost = exactMatchBoost
		}
		e.candidates = append(e.candidates, Candidate{
			Code:        entry.Code,
			Text:        entry.Text,
			Weight:      entry.Weight + boost,
			OriginIndex: entry.OriginIndex,
			Hint:        remainingCode(e.buffer, entry.Code, wildcardMode),
		})
	}

	// 查拼音词典（如果启用混输）
	if e.config.PinyinMixedEnabled && e.pinyinDict != nil {
		for _, entry := range e.pinyinDict.Lookup(e.buffer, false, maxCandidates) {
			// 避免与已有候选重复（按汉字去重）
			dup := false
			for i := range e.candidates {
				if e.candidates[i].Text == entry.Text {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			// 拼音精确匹配加成低于五笔，前缀匹配不加成
			boost := uint32(0)
			if len(entry.Code) == bufferLen {
				boost = pinyinExactBoost
			}
			e.candidates = append(e.candidates, Candidate{
				Code:        entry.Code,
				Text:        entry.Text,
				Weight:      entry.Weight + boost,
				OriginIndex: entry.OriginIndex,
				Hint:        remainingCode(e.buffer, entry.Code, false),
			})
		}
	}

	// 仅常用字：过滤含 GB2312 之外汉字的候选（只影响可见候选，不影响 codeExists）；
	// 之后的 matchCount 即过滤后的可见匹配数，四码唯一自动上屏据此判定
	if e.config.CommonCharsOnly {
		e.candidates = filterCandidates(e.candidates, func(c *Candidate) bool { return IsGB2312Text(c.Text) })
	}

	// 逐码提示关闭：只保留精确匹配（编码长度 == 输入长度；z 通配本身即等长）
	e.matchCount = len(e.candidates)
	if !e.config.CodeHint {
		e.candidates = filterCandidates(e.candidates, func(c *Candidate) bool { return len(c.Code) == bufferLen })
	}

	sortCandidates(e.candidates)
	if len(e.candidates) > maxCandidates {
		e.candidates = e.candidates[:maxCandidates]
	}
}

// filterCandidates 原地保留满足条件的候选（对应 Rust Vec::retain，保持顺序）
func filterCandidates(list []Candidate, keep func(*Candidate) bool) []Candidate {
	kept := list[:0]
	for i := range list {
		if keep(&list[i]) {
			kept = append(kept, list[i])
		}
	}
	return kept
}

// SetConfig 更新配置（运行时由 FFI 调用）；候选数钳制到 [1, 10]
func (e *InputEngine) SetConfig(autoCommitUnique4, autoCommitFirst5 bool, enterKeyAction, emptyCodeAction uint8, candidateCount int, pinyinMixedEnabled bool) {
	e.config.AutoCommitOnUniqueFour = autoCommitUnique4
	e.config.AutoCommitFirstFive = autoCommitFirst5
	e.config.EnterKeyAction = enterKeyAction
	e.config.EmptyCodeAction = emptyCodeAction
	// 候选数下限 1（0 会导致候选恒空 + 翻页页码无界增长），上限 10
	e.config.CandidateCount = min(max(candidateCount, 1), 10)
	e.config.PinyinMixedEnabled = pinyinMixedEnabled
}

// SetCodeHint 设置逐码提示开关（true=显示前缀匹配补充候选并带编码提示）
func (e *InputEngine) SetCodeHint(enabled bool) { e.config.CodeHint = enabled }

// SetCommonCharsOnly 设置「仅常用字」开关（true=过滤 GB2312 之外的汉字候选）
func (e *InputEngine) SetCommonCharsOnly(enabled bool) { e.config.CommonCharsOnly = enabled }

// SetAutoPhrase 设置「自动造词」开关；关闭时清空序列与计数
func (e *InputEngine) SetAutoPhrase(enabled bool) {
	e.config.AutoPhrase = enabled
	if !enabled {
		e.phraseSeq = e.phraseSeq[:0]
		clear(e.phraseCounts)
	}
}

// SetAssociation 设置「词语联想」开关；关闭时立即退出联想态
func (e *InputEngine) SetAssociation(enabled bool) {
	e.config.Association = enabled
	if !enabled {
		e.cancelAssociation()
	}
}

// PreviewWordCode 预览：按五笔 86 词组规则为词计算编码（失败返回 false）
func (e *InputEngine) PreviewWordCode(word string) (string, bool) {
	return e.dict.PhraseCode(word)
}

// AddCustomWord 按词自动计算编码并添加为自造词，成功返回编码；失败返回 ErrUnencodable / ErrExists
func (e *InputEngine) AddCustomWord(word string) (string, error) {
	code, ok := e.dict.PhraseCode(word)
	if !ok {
		return "", ErrUnencodable
	}
	if _, ok := e.dict.ShortestCodeOf(word); ok {
		return "", ErrExists
	}
	if e.userDict.AddCustom(code, word, customWordWeight) {
		return code, nil
	}
	return "", ErrExists
}

// RemoveCustomWord 删除一条自造词（按词 + 编码）
func (e *InputEngine) RemoveCustomWord(word, code string) bool {
	return e.userDict.RemoveCustom(code, word)
}

// CustomWord 自造词（词, 编码）
type CustomWord struct {
	Text string
	Code string
}

// CustomWords 全部自造词，按编码排序
func (e *InputEngine) CustomWords() []CustomWord {
	var list []CustomWord
	for _, u := range e.userDict.CustomEntries() {
		list = append(list, CustomWord{Text: u.Text, Code: u.Code})
	}
	return list
}

// BreakPhraseSeq 自动造词：打断连续逐字上屏序列（宿主对引擎看不到的直通按键也经 FFI 调用）
func (e *InputEngine) BreakPhraseSeq() {
	e.phraseSeq = e.phraseSeq[:0]
}

// noteCommit 自动造词：记录一次五笔上屏（简体内部值）。非单个汉字（多字词等）视为打断。
// 对以最新字结尾的 2–4 字后缀，码表与用户词典都没有的计数加一，累计第 2 次时入库为自造词。
func (e *InputEngine) noteCommit(text string) {
	c, size := utf8.DecodeRuneInString(text)
	singleHan := size > 0 && size == len(text) && isHan(c)
	if !e.config.AutoPhrase || !singleHan {
		e.BreakPhraseSeq()
		return
	}
	e.phraseSeq = append(e.phraseSeq, text)
	if len(e.phraseSeq) > 4 {
		e.phraseSeq = append(e.phraseSeq[:0], e.phraseSeq[1:]...)
	}
	for n := 2; n <= len(e.phraseSeq); n++ {
		word := strings.Join(e.phraseSeq[len(e.phraseSeq)-n:], "")
		if _, ok := e.dict.ShortestCodeOf(word); ok {
			continue
		}
		code, ok := e.dict.PhraseCode(word)
		if !ok {
			continue
		}
		if e.userDict.Contains(code, word) {
			continue
		}
		if _, ok := e.phraseCounts[word]; !ok && len(e.phraseCounts) >= autoPhraseCountCap {
			clear(e.phraseCounts)
		}
		e.phraseCounts[word]++
		if e.phraseCounts[word] >= autoPhraseThreshold {
			delete(e.phraseCounts, word)
			e.userDict.AddCustom(code, word, customWordWeight)
		}
	}
}

// UserDict 获取用户词典（用于保存等操作）
func (e *InputEngine) UserDict() *UserDict { return e.userDict }

// LoadUserDict 从磁盘加载用户词典（加载失败退化为空词典）
func (e *InputEngine) LoadUserDict(path string) {
	d, err := LoadUserDict(path)
	if err != nil {
		d = NewUserDict()
	}
	e.SetUserDict(d)
}

// SetUserDict 用已构建好的用户词典替换当前词典；nil 视为空词典
func (e *InputEngine) SetUserDict(d *UserDict) {
	if d == nil {
		d = NewUserDict()
	}
	e.userDict = d
}

// AddUserWord 手动添加用户词条（权重 500）
func (e *InputEngine) AddUserWord(code, text string) {
	e.userDict.Add(code, text, 500)
}

// RemoveUserWord 删除用户词条
func (e *InputEngine) RemoveUserWord(code, text string) bool {
	return e.userDict.Remove(code, text)
}

// ResetInput 把引擎清回已知干净状态（空组合缓冲 + 中文模式），供 panic 恢复后调用
func (e *InputEngine) ResetInput() {
	e.BreakPhraseSeq()
	e.reset()
	e.mode = ModeChinese
	e.afterDigit = false
}
