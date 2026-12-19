// 对应 src/engine.rs
package hangewubi

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

func createTestEngine() *InputEngine {
	d := NewDictEngine()
	d.LoadFromStr(`a	工	9999
aa	式	5000
aad	芝	2000
aadk	芽	1500
aadn	萌	1200
ab	节	4000
abcn	苦	3000
b	了	9998
bbbb	子	5500
gglf	王	8000
`)
	cfg := DefaultConfig()
	cfg.CandidateCount = 5
	cfg.AutoCommitOnUniqueFour = true
	cfg.WildcardZEnabled = true
	return NewInputEngine(d, NewUserDict(), cfg)
}

func dictFrom(s string) *DictEngine {
	d := NewDictEngine()
	d.LoadFromStr(s)
	return d
}

func act(t *testing.T, got, want EngineAction, msg ...any) {
	t.Helper()
	if got != want {
		t.Fatalf("动作不符 %v: got %v, want %v", msg, got, want)
	}
}

func typeKeys(e *InputEngine, keys string) {
	for _, c := range keys {
		e.HandleKey(c)
	}
}

func typeLast(e *InputEngine, keys string) EngineAction {
	last := Reset
	for _, c := range keys {
		last = e.HandleKey(c)
	}
	return last
}

func texts(e *InputEngine) []string {
	out := []string{}
	for _, c := range e.Candidates() {
		out = append(out, c.Text)
	}
	return out
}

func anyText(list []Candidate, text string) bool {
	for _, c := range list {
		if c.Text == text {
			return true
		}
	}
	return false
}

func countText(list []Candidate, text string) int {
	n := 0
	for _, c := range list {
		if c.Text == text {
			n++
		}
	}
	return n
}

func hintOf(t *testing.T, e *InputEngine, text string) string {
	t.Helper()
	for _, c := range e.Candidates() {
		if c.Text == text {
			return c.Hint
		}
	}
	t.Fatalf("当前页无候选 %q", text)
	return ""
}

func spaceTemp(t *testing.T, e *InputEngine) EngineAction {
	t.Helper()
	a, ok := e.HandleSpaceForTempEnglish()
	if !ok {
		t.Fatal("HandleSpaceForTempEnglish 应返回 Some")
	}
	return a
}

func TestBasicInput(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandleKey('a'), UpdateCandidates)
	assertEq(t, e.Buffer(), "a")
	assertTrue(t, len(e.Candidates()) > 0)
	assertTrue(t, anyText(e.Candidates(), "工"))
}

func TestSpaceSelect(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	act(t, e.HandleSpace(), Commit("工"))
	assertEq(t, e.Buffer(), "")
}

func TestNumberSelect(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	act(t, e.HandleNumber(1), Commit("工"))
}

func TestFourCodeAutoCommit(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('g')
	e.HandleKey('g')
	e.HandleKey('l')
	act(t, e.HandleKey('f'), Commit("王"))
	assertEq(t, e.Buffer(), "")
}

func createDupeTestEngine() *InputEngine {
	// abcd 为四码重码（候选≥2），不会四码唯一上屏；e 为另一个起首码
	cfg := DefaultConfig()
	cfg.AutoCommitFirstFive = true
	return NewInputEngine(dictFrom("abcd\t重\t5000\nabcd\t码\t4000\ne\t鹅\t9000\n"), NewUserDict(), cfg)
}

func TestFifthCodePushesFirstCandidate(t *testing.T) {
	e := createDupeTestEngine()
	typeKeys(e, "abcd")
	assertTrue(t, len(e.Candidates()) >= 2)
	assertEq(t, e.Buffer(), "abcd")
	// 第五码：顶前字首选 "重" 上屏，新键 e 起新字
	act(t, e.HandleKey('e'), Commit("重"))
	assertEq(t, e.Buffer(), "e")
	assertTrue(t, len(e.Candidates()) > 0)
	assertTrue(t, anyText(e.Candidates(), "鹅"))
}

func TestFifthCodeNoDeadLock(t *testing.T) {
	e := createDupeTestEngine()
	typeKeys(e, "abcd")
	act(t, e.HandleKey('a'), Commit("重"))
	assertEq(t, e.Buffer(), "a")
	assertTrue(t, len(e.Candidates()) > 0)
}

func TestSelfLearningReorders(t *testing.T) {
	e := NewInputEngine(dictFrom("ab\t甲\t5000\nab\t乙\t4000\n"), NewUserDict(), DefaultConfig())
	typeKeys(e, "ab")
	assertEq(t, e.Candidates()[0].Text, "甲")
	act(t, e.HandleNumber(2), Commit("乙"))
	typeKeys(e, "ab")
	assertEq(t, e.Candidates()[0].Text, "乙")
	assertTrue(t, e.Candidates()[0].IsUser)
}

func TestFourCodeZeroMatchKeepsBuffer(t *testing.T) {
	e := createTestEngine()
	e.config.EmptyCodeAction = 2
	typeKeys(e, "abp")
	assertEq(t, e.Buffer(), "abp")
	assertEq(t, len(e.Candidates()), 0)
	act(t, e.HandleKey('q'), UpdateCandidates)
	assertEq(t, e.Buffer(), "abp")
	e.HandleBackspace()
	assertEq(t, e.Buffer(), "ab")
}

func TestPunctuationWithZeroCandidateClearsBuffer(t *testing.T) {
	e := createTestEngine()
	e.config.EmptyCodeAction = 2
	typeKeys(e, "abp")
	assertEq(t, len(e.Candidates()), 0)
	act(t, e.HandlePunctuation(','), Commit("，"))
	assertEq(t, e.Buffer(), "")
}

func TestSpaceNumberWithZeroCandidateSwallowed(t *testing.T) {
	e := createTestEngine()
	e.config.EmptyCodeAction = 2
	typeKeys(e, "abp")
	act(t, e.HandleSpace(), UpdateCandidates)
	assertEq(t, e.Buffer(), "abp")
	act(t, e.HandleNumber(1), UpdateCandidates)
	assertEq(t, e.Buffer(), "abp")
	e.HandleBackspace()
	assertEq(t, e.Buffer(), "ab")
}

func TestFifthCodeRejectedWhenAutoCommitOff(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AutoCommitFirstFive = false
	e := NewInputEngine(dictFrom("abcd\t重\t5000\nabcd\t码\t4000\n"), NewUserDict(), cfg)
	typeKeys(e, "abcd")
	assertEq(t, e.Buffer(), "abcd")
	assertTrue(t, len(e.Candidates()) >= 2)
	act(t, e.HandleKey('e'), UpdateCandidates)
	assertEq(t, e.Buffer(), "abcd")
	assertTrue(t, len(e.Candidates()) >= 2)
}

func TestSetUserDictReplaces(t *testing.T) {
	e := createTestEngine()
	ud := NewUserDict()
	ud.Add("a", "替换", 500)
	e.SetUserDict(ud)
	e.HandleKey('a')
	assertTrue(t, anyText(e.Candidates(), "替换"))
}

func TestCandidateCountClamped(t *testing.T) {
	e := createTestEngine()
	e.SetConfig(true, true, 0, 0, 0, false)
	e.HandleKey('a')
	assertEq(t, len(e.Candidates()), 1)
}

func TestFifthCodePushesCurrentPageFirst(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CandidateCount = 2
	e := NewInputEngine(dictFrom("abcd\t甲\t5000\nabcd\t乙\t4000\nabcd\t丙\t3000\nabcd\t丁\t2000\ne\t鹅\t9000\n"), NewUserDict(), cfg)
	typeKeys(e, "abcd")
	e.NextPage()
	assertEq(t, e.Candidates()[0].Text, "丙")
	act(t, e.HandleKey('e'), Commit("丙"))
	assertEq(t, e.Buffer(), "e")
}

func TestNumberSelectDoesNotCrossPage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CandidateCount = 2
	e := NewInputEngine(dictFrom("abcd\t甲\t5000\nabcd\t乙\t4000\nabcd\t丙\t3000\nabcd\t丁\t2000\n"), NewUserDict(), cfg)
	typeKeys(e, "abcd")
	assertEq(t, len(e.Candidates()), 2)
	act(t, e.HandleNumber(3), Unhandled)
	assertEq(t, e.Buffer(), "abcd")
	act(t, e.HandleNumber(2), Commit("乙"))
}

func TestPageRoundtripAndSelectOnTargetPage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CandidateCount = 2
	e := NewInputEngine(dictFrom("abcd\t甲\t5000\nabcd\t乙\t4000\nabcd\t丙\t3000\nabcd\t丁\t2000\n"), NewUserDict(), cfg)
	typeKeys(e, "abcd")
	act(t, e.NextPage(), UpdateCandidates)
	assertEq(t, e.Candidates()[1].Text, "丁")
	act(t, e.NextPage(), Unhandled)
	act(t, e.PrevPage(), UpdateCandidates)
	assertEq(t, e.Candidates()[0].Text, "甲")
	e.NextPage()
	act(t, e.HandleNumber(2), Commit("丁"))

	typeKeys(e, "abcd")
	first := e.Candidates()[0].Text
	e.NextPage()
	e.PrevPage()
	act(t, e.HandleSpace(), Commit(first))
}

func TestExactMatchRanksFirstAfterClamp(t *testing.T) {
	e := NewInputEngine(dictFrom("a\t甲\t1\nab\t乙\t9000000\n"), NewUserDict(), DefaultConfig())
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "甲")
}

func TestUserDictBeatsClampedExact(t *testing.T) {
	e := NewInputEngine(dictFrom("a\t甲\t9000000\n"), NewUserDict(), DefaultConfig())
	e.AddUserWord("a", "用户")
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "用户")
	assertTrue(t, e.Candidates()[0].IsUser)
}

func TestBackspace(t *testing.T) {
	e := createTestEngine()
	typeKeys(e, "ab")
	assertEq(t, e.Buffer(), "ab")
	act(t, e.HandleBackspace(), UpdateCandidates)
	assertEq(t, e.Buffer(), "a")
}

func TestEscape(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	act(t, e.HandleEscape(), Reset)
	assertEq(t, e.Buffer(), "")
}

func TestEnterRaw(t *testing.T) {
	e := createTestEngine()
	typeKeys(e, "ab")
	act(t, e.HandleEnter(), Commit("ab"))
}

func TestEnglishMode(t *testing.T) {
	e := createTestEngine()
	e.ToggleMode()
	assertEq(t, e.Mode(), ModeEnglish)
	act(t, e.HandleKey('a'), Commit("a"))
}

func TestUserDictPriority(t *testing.T) {
	e := createTestEngine()
	e.AddUserWord("a", "自定义")
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "自定义")
	assertTrue(t, e.Candidates()[0].IsUser)
}

func TestEmptyOperations(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandleSpace(), Unhandled)
	act(t, e.HandleBackspace(), Unhandled)
	act(t, e.HandleEscape(), Unhandled)
	act(t, e.HandleEnter(), Unhandled)
}

func TestPunctuationChineseMode(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandlePunctuation(','), Commit("，"))
	act(t, e.HandlePunctuation('.'), Commit("。"))
}

func TestPunctuationEnglishMode(t *testing.T) {
	e := createTestEngine()
	e.ToggleMode()
	act(t, e.HandlePunctuation(','), Commit(","))
}

func TestDotAfterDigitStaysHalfWidth(t *testing.T) {
	e := createTestEngine()
	// 3.14
	act(t, e.HandleNumber(3), Unhandled)
	act(t, e.HandlePunctuation('.'), Commit("."))
	act(t, e.HandleNumber(1), Unhandled)
	act(t, e.HandleNumber(4), Unhandled)
	// 192.168.1.1：每个小数点前都紧挨数字
	for _, n := range []int{1, 9, 2} {
		e.HandleNumber(n)
	}
	act(t, e.HandlePunctuation('.'), Commit("."))
	e.HandleNumber(1)
	act(t, e.HandlePunctuation('.'), Commit("."))
	// 小数点本身不是数字：连按第二个 `.` 恢复为句号
	act(t, e.HandlePunctuation('.'), Commit("。"))
}

func TestDotAfterDigitThenOtherKeyIsFullWidth(t *testing.T) {
	others := []func(*InputEngine) EngineAction{
		func(e *InputEngine) EngineAction { return e.HandleKey('a') },
		func(e *InputEngine) EngineAction { return e.HandleSpace() },
		func(e *InputEngine) EngineAction { return e.HandlePunctuation(',') },
		func(e *InputEngine) EngineAction { return e.HandleBackspace() },
		func(e *InputEngine) EngineAction { return e.HandleEscape() },
	}
	for _, other := range others {
		e := createTestEngine()
		e.HandleNumber(3)
		other(e)
		// 清掉可能残留的在途编码，只验证 `.` 的输出
		e.ResetInput()
		act(t, e.HandlePunctuation('.'), Commit("。"))
	}
	// 数字后隔了字母再按 `.`：先上屏候选再接句号
	e := createTestEngine()
	e.HandleNumber(3)
	e.HandleKey('a')
	act(t, e.HandlePunctuation('.'), Commit("工。"))
}

func TestDotAfterNumberSelectIsFullWidth(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	act(t, e.HandleNumber(1), Commit("工"))
	act(t, e.HandlePunctuation('.'), Commit("。"))
}

func TestDotAfterDigitOtherKeyClearsState(t *testing.T) {
	others := []func(*InputEngine) EngineAction{
		func(e *InputEngine) EngineAction { return e.HandleSpace() },
		func(e *InputEngine) EngineAction { return e.HandleBackspace() },
		func(e *InputEngine) EngineAction { return e.HandleEscape() },
		func(e *InputEngine) EngineAction { return e.HandlePunctuation(',') },
	}
	for _, other := range others {
		e := createTestEngine()
		e.HandleNumber(3)
		other(e)
		act(t, e.HandlePunctuation('.'), Commit("。"))
	}
}

func TestHalfWidthSymbolsAndEllipsis(t *testing.T) {
	e := createTestEngine()
	for _, ch := range []rune{'@', '#', '%', '&', '+', '=', '*'} {
		act(t, e.HandlePunctuation(ch), Commit(string(ch)))
	}
	act(t, e.HandlePunctuation('^'), Commit("……"))
	e.HandleKey('a')
	act(t, e.HandlePunctuation('*'), Commit("工*"))
}

func TestPunctuationWithPendingCode(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	act(t, e.HandlePunctuation(','), Commit("工，"))
	assertEq(t, e.Buffer(), "")
}

func TestEmptyCodeToTempEnglish(t *testing.T) {
	e := createTestEngine()
	for _, c := range "hello" {
		act(t, e.HandleKey(c), UpdateCandidates)
	}
	assertEq(t, e.Mode(), ModeTempEnglish)
	assertEq(t, e.Buffer(), "hello")
	act(t, e.HandleEnter(), Commit("hello"))
	assertEq(t, e.Buffer(), "")
}

func TestEmptyCodeMidCodeToTempEnglish(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	e.HandleKey('x')
	assertEq(t, e.Mode(), ModeTempEnglish)
	assertEq(t, e.Buffer(), "ax")
	e.HandleKey('1')
	act(t, spaceTemp(t, e), Commit("ax1"))
}

func TestEmptyCodeWildcardPrefixNotTempEnglish(t *testing.T) {
	e := createTestEngine()
	e.HandleKey('a')
	e.HandleKey('z')
	assertTrue(t, len(e.Candidates()) == 0 || e.Mode() == ModeChinese)
	e.HandleKey('z')
	e.HandleKey('z')
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "azzz")
}

func TestEmptyCodeRejectWhenNotTempEnglish(t *testing.T) {
	for _, action := range []uint8{1, 2} {
		e := createTestEngine()
		e.config.EmptyCodeAction = action
		typeKeys(e, "aaaa")
		assertEq(t, e.Mode(), ModeChinese)
		assertEq(t, e.Buffer(), "aaa")
	}
}

func TestTakeBeep(t *testing.T) {
	for _, c := range []struct {
		action uint8
		expect bool
	}{{1, true}, {2, false}} {
		e := createTestEngine()
		e.config.EmptyCodeAction = c.action
		typeKeys(e, "aaaa")
		assertEq(t, e.TakeBeep(), c.expect)
		assertTrue(t, !e.TakeBeep(), "取走后应复位")
	}
	e := createTestEngine()
	e.config.EmptyCodeAction = 1
	e.HandleKey('a')
	assertTrue(t, !e.TakeBeep())
}

func TestEmptyCodeSkippedWithPinyinMixed(t *testing.T) {
	e := createTestEngine()
	e.config.PinyinMixedEnabled = true
	e.pinyinDict = NewDictEngine()
	e.HandleKey('h')
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "h")
}

func realDictEngine(t *testing.T) *InputEngine {
	t.Helper()
	cfg := DefaultConfig()
	cfg.CandidateCount = 5
	cfg.AutoCommitOnUniqueFour = true
	cfg.WildcardZEnabled = true
	return NewInputEngine(loadRealDict(t), NewUserDict(), cfg)
}

// candPairs 当前候选（文本 + 编码）
func candPairs(e *InputEngine) [][2]string {
	out := [][2]string{}
	for _, c := range e.Candidates() {
		out = append(out, [2]string{c.Text, c.Code})
	}
	return out
}

// freshCandidates 全新会话下敲 keys 后的候选（文本 + 编码）
func freshCandidates(t *testing.T, keys string) [][2]string {
	t.Helper()
	e := realDictEngine(t)
	typeKeys(e, keys)
	return candPairs(e)
}

func freshSpace(t *testing.T, keys string) EngineAction {
	t.Helper()
	e := realDictEngine(t)
	typeKeys(e, keys)
	return e.HandleSpace()
}

func assertSameAsFresh(t *testing.T, e *InputEngine, keys string) {
	t.Helper()
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), keys)
	got := candPairs(e)
	assertTrue(t, len(got) > 0, keys, "应有候选")
	assertEq(t, got, freshCandidates(t, keys), keys, "候选应与全新会话一致")
}

func TestEmptyCodeBackspaceRestoresWubiCandidates(t *testing.T) {
	// 真实码表：ab 有候选（节…），abb 空码转临时英文；退格回到 ab 须回中文并恢复候选
	e := realDictEngine(t)
	typeKeys(e, "abb")
	assertEq(t, e.Mode(), ModeTempEnglish)
	act(t, e.HandleBackspace(), UpdateCandidates)
	assertSameAsFresh(t, e, "ab")
	// 恢复后继续敲码照常出字
	e.HandleKey('c')
	assertSameAsFresh(t, e, "abc")
	act(t, e.HandleSpace(), freshSpace(t, "abc"))

	// 第四码空码（aaa 有候选，aaab 无）：退格回 aaa
	e = realDictEngine(t)
	typeKeys(e, "aaab")
	assertEq(t, e.Mode(), ModeTempEnglish)
	e.HandleBackspace()
	assertSameAsFresh(t, e, "aaa")

	// 空码后继续敲了多个字母：逐个退格，回到有码前缀时恢复
	e = realDictEngine(t)
	typeKeys(e, "abbxyq")
	for i := 0; i < 3; i++ {
		e.HandleBackspace()
		assertEq(t, e.Mode(), ModeTempEnglish)
	}
	assertEq(t, e.Buffer(), "abb")
	e.HandleBackspace()
	assertSameAsFresh(t, e, "ab")
}

func TestEmptyCodeBackspaceToEmptyThenNewCode(t *testing.T) {
	// 空码 -> 退格删光（含对空缓冲多退几次）-> 再敲有效编码，候选与全新会话一致
	for _, bad := range []string{"abb", "aaab", "abbx", "gbcxyz"} {
		for _, extra := range []int{0, 3} {
			e := realDictEngine(t)
			typeKeys(e, bad)
			for i := 0; i < len(bad)+extra; i++ {
				e.HandleBackspace()
			}
			assertEq(t, e.Buffer(), "")
			assertEq(t, e.Mode(), ModeChinese)
			typeKeys(e, "ab")
			assertSameAsFresh(t, e, "ab")
		}
	}
	// 第五码顶字后跟空码再退格
	e := realDictEngine(t)
	typeKeys(e, "gggg")
	committed := e.HandleKey('a')
	assertEq(t, committed.Kind, ActionCommit)
	typeKeys(e, "bb")
	e.HandleBackspace()
	assertSameAsFresh(t, e, "ab")
}

func TestSemicolonTempEnglishBackspaceStaysEnglish(t *testing.T) {
	// 分号主动引导的临时英文：退格到有码前缀也保持英文（只有空码自动转入的才回五笔）
	e := realDictEngine(t)
	e.HandleSemicolon()
	typeKeys(e, "abb")
	e.HandleBackspace()
	assertEq(t, e.Mode(), ModeTempEnglish)
	assertEq(t, e.Buffer(), "ab")
	assertTrue(t, len(e.Candidates()) == 0)
}

func TestSemicolonTempEnglish(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandleSemicolon(), UpdateCandidates)
	assertEq(t, e.Mode(), ModeTempEnglish)
	typeKeys(e, "hi")
	assertEq(t, e.Buffer(), "hi")
	act(t, e.HandleEnter(), Commit("hi"))
	assertEq(t, e.Mode(), ModeChinese)
}

func TestUppercaseTempEnglish(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandleUppercase('H'), UpdateCandidates)
	assertEq(t, e.Mode(), ModeTempEnglish)
	assertEq(t, e.Buffer(), "H")
	typeKeys(e, "ello")
	assertEq(t, e.Buffer(), "Hello")
	act(t, e.HandleEnter(), Commit("Hello"))
	assertEq(t, e.Mode(), ModeChinese)
}

func TestTempEnglishDigitsAppended(t *testing.T) {
	e := createTestEngine()
	e.HandleUppercase('W')
	typeKeys(e, "in")
	act(t, e.HandleNumber(1), UpdateCandidates)
	act(t, e.HandleNumber(0), UpdateCandidates)
	assertEq(t, e.Buffer(), "Win10")
	act(t, e.HandleEnter(), Commit("Win10"))
	assertEq(t, e.Mode(), ModeChinese)
}

func TestTempEnglishPunctuationAppended(t *testing.T) {
	e := createTestEngine()
	e.HandleUppercase('M')
	e.HandleKey('r')
	act(t, e.HandlePunctuation('.'), UpdateCandidates)
	e.HandleUppercase('S')
	e.HandleKey('m')
	assertEq(t, e.Buffer(), "Mr.Sm")
	act(t, e.HandlePunctuation(','), UpdateCandidates)
	act(t, e.HandleQuote(), UpdateCandidates)
	assertEq(t, e.Buffer(), "Mr.Sm,'")
	act(t, e.HandleEnter(), Commit("Mr.Sm,'"))
}

func TestUppercaseWithPendingCodeKeepsCode(t *testing.T) {
	e := createTestEngine()
	typeKeys(e, "ab")
	act(t, e.HandleUppercase('C'), UpdateCandidates)
	assertEq(t, e.Mode(), ModeTempEnglish)
	assertEq(t, e.Buffer(), "abC")
	act(t, spaceTemp(t, e), Commit("abC"))
	assertEq(t, e.Mode(), ModeChinese)
}

func TestEnglishPunctState(t *testing.T) {
	e := createTestEngine()
	assertTrue(t, e.ChinesePunct())
	assertTrue(t, !e.ToggleChinesePunct())
	assertTrue(t, !e.ChinesePunct())
	for _, ch := range []rune{',', '.', '?', '!', '(', '"', '^', '$'} {
		act(t, e.HandlePunctuation(ch), Commit(string(ch)))
	}
	e.HandleKey('a')
	act(t, e.HandlePunctuation(','), Commit("工,"))
	act(t, e.HandlePunctuation('/'), Unhandled)
	assertTrue(t, e.ToggleChinesePunct())
	act(t, e.HandlePunctuation(','), Commit("，"))
}

// pressPunctKey 按 macOS 宿主分发驱动一个 ASCII 标点键：`;` / `'` 走各自入口，其余走 HandlePunctuation
func pressPunctKey(e *InputEngine, ch rune) EngineAction {
	switch ch {
	case ';':
		return e.HandleSemicolon()
	case '\'':
		return e.HandleQuote()
	}
	return e.HandlePunctuation(ch)
}

func TestEnglishPunctAllASCIISymbolsHalfWidth(t *testing.T) {
	const keys = "`~!@#$%^&*()-_=+[]{}\\|;:'\",<.>/?"
	assertEq(t, len([]rune(keys)), 32)
	for _, ch := range keys {
		// (a) 无在途编码：最终上屏即字符本身（Unhandled = 放行）
		e := createTestEngine()
		e.SetChinesePunct(false)
		switch a := pressPunctKey(e, ch); a.Kind {
		case ActionCommit:
			assertEq(t, a.Text, string(ch), "(a) key=", string(ch))
		case ActionUnhandled:
		default:
			t.Fatalf("(a) key=%c: %v", ch, a)
		}
		assertEq(t, e.Mode(), ModeChinese, "(a) key=", string(ch))

		// (b) 有在途编码且有候选：顶字首选 + 半角标点
		e = NewInputEngine(dictFrom("a\t工\t9999\n"), NewUserDict(), DefaultConfig())
		e.SetChinesePunct(false)
		e.HandleKey('a')
		assertEq(t, len(e.Candidates()), 1)
		act(t, pressPunctKey(e, ch), Commit("工"+string(ch)), "(b) key=", string(ch))

		// 有码但零候选：只上屏该标点
		e = createTestEngine()
		e.SetChinesePunct(false)
		e.config.EmptyCodeAction = 2
		typeKeys(e, "abp")
		assertEq(t, len(e.Candidates()), 0)
		a := pressPunctKey(e, ch)
		if a.Kind != ActionCommit {
			t.Fatalf("(b0) key=%c: %v", ch, a)
		}
		assertEq(t, a.Text, string(ch), "(b0) key=", string(ch))
	}
	// (c) 数字后的 `.`
	e := createTestEngine()
	e.SetChinesePunct(false)
	e.HandleNumber(3)
	act(t, e.HandlePunctuation('.'), Commit("."))

	// 引号状态机不介入也不被推进
	e = createTestEngine()
	e.SetChinesePunct(false)
	for i := 0; i < 2; i++ {
		act(t, e.HandlePunctuation('"'), Commit("\""))
		act(t, e.HandleQuote(), Commit("'"))
	}
	e.SetChinesePunct(true)
	act(t, e.HandlePunctuation('"'), Commit("“"))
	act(t, e.HandleQuote(), Commit("‘"))
}

func TestHalfWidthDefaultUnchanged(t *testing.T) {
	e := createTestEngine()
	assertTrue(t, !e.FullWidth())
	act(t, e.HandleSpace(), Unhandled)
	act(t, e.HandleNumber(3), Unhandled)
	act(t, e.HandlePunctuation('/'), Unhandled)
	e.ToggleMode()
	act(t, e.HandleKey('a'), Commit("a"))
	act(t, e.HandleNumber(3), Unhandled)
	act(t, e.HandleSpace(), Unhandled)
	act(t, e.HandlePunctuation(','), Commit(","))
}

func TestFullWidthEnglishMode(t *testing.T) {
	e := createTestEngine()
	assertTrue(t, e.ToggleFullWidth())
	e.ToggleMode()
	act(t, e.HandleKey('a'), Commit("ａ"))
	act(t, e.HandleUppercase('A'), Commit("Ａ"))
	act(t, e.HandleNumber(3), Commit("３"))
	act(t, e.HandleNumber(0), Commit("０"))
	act(t, e.HandleSpace(), Commit("　"))
	act(t, e.HandlePunctuation(','), Commit("，"))
	act(t, e.HandlePunctuation('/'), Commit("／"))
	act(t, e.HandleSemicolon(), Commit("；"))
	act(t, e.HandleQuote(), Commit("＇"))
	assertTrue(t, !e.ToggleFullWidth())
	act(t, e.HandleKey('a'), Commit("a"))
}

func TestFullWidthChineseMode(t *testing.T) {
	e := createTestEngine()
	e.ToggleFullWidth()
	act(t, e.HandleNumber(1), Commit("１"))
	act(t, e.HandleSpace(), Commit("　"))
	act(t, e.HandlePunctuation(','), Commit("，"))
	act(t, e.HandlePunctuation('@'), Commit("＠"))
	act(t, e.HandlePunctuation('/'), Commit("／"))
	e.HandleNumber(3)
	act(t, e.HandlePunctuation('.'), Commit("．"))
	e.ToggleChinesePunct()
	act(t, e.HandlePunctuation(','), Commit("，"))
	act(t, e.HandlePunctuation('.'), Commit("．"))
	e.HandleKey('a')
	assertEq(t, e.Buffer(), "a")
	act(t, e.HandleSpace(), Commit("工"))
}

func TestFullWidthTempEnglishCommit(t *testing.T) {
	e := createTestEngine()
	e.ToggleFullWidth()
	e.HandleUppercase('M')
	e.HandleKey('r')
	e.HandlePunctuation('.')
	e.HandleNumber(2)
	assertEq(t, e.Buffer(), "Mr.2")
	act(t, e.HandleEnter(), Commit("Ｍｒ．２"))
	e.HandleUppercase('A')
	act(t, spaceTemp(t, e), Commit("Ａ"))
}

func TestTempEnglishEscape(t *testing.T) {
	e := createTestEngine()
	e.HandleSemicolon()
	typeKeys(e, "te")
	act(t, e.HandleEscape(), Reset)
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "")
}

func TestTempEnglishBackspace(t *testing.T) {
	e := createTestEngine()
	e.HandleSemicolon()
	typeKeys(e, "ab")
	e.HandleBackspace()
	assertEq(t, e.Buffer(), "a")
	e.HandleBackspace()
	assertEq(t, e.Mode(), ModeChinese)
}

func TestEnginePairedPunctuation(t *testing.T) {
	e := createTestEngine()
	act(t, e.HandlePunctuation('"'), Commit("“"))
	act(t, e.HandlePunctuation('"'), Commit("”"))
}

// ==================== 拼音混输 ====================

func createPinyinTestEngine() *InputEngine {
	cfg := DefaultConfig()
	cfg.PinyinMixedEnabled = true
	e := NewInputEngine(dictFrom("a\t工\t9999\naa\t式\t5000\ngglf\t王\t8000\ngggg\t王\t7000\nbbbb\t子\t5500\n"), NewUserDict(), cfg)
	e.SetPinyinDict(dictFrom("wang\t王\t9000\nwang\t网\t8500\nwang\t忘\t7000\nwang\t望\t6500\n" +
		"wo\t我\t9500\nwo\t窝\t3000\nni\t你\t9400\nnihao\t你好\t9100\n" +
		"zhongguo\t中国\t9000\nzhong\t中\t8000\nzhong\t钟\t5000\n"))
	return e
}

func TestPinyinCandidatesAppear(t *testing.T) {
	e := createPinyinTestEngine()
	typeKeys(e, "wo")
	assertTrue(t, len(e.Candidates()) > 0)
	assertTrue(t, anyText(e.Candidates(), "我"))
}

func TestWubiPriorityOverPinyin(t *testing.T) {
	e := createPinyinTestEngine()
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "工")
}

func TestPinyinLongInput(t *testing.T) {
	e := createPinyinTestEngine()
	typeKeys(e, "nihao")
	assertTrue(t, anyText(e.Candidates(), "你好"))
}

func TestPinyinNoAutoCommitAtFour(t *testing.T) {
	e := createPinyinTestEngine()
	typeKeys(e, "ggl")
	act(t, e.HandleKey('f'), UpdateCandidates)
}

func TestPinyinDisabled(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PinyinMixedEnabled = false
	e := NewInputEngine(dictFrom("a\t工\t9999\n"), NewUserDict(), cfg)
	e.SetPinyinDict(dictFrom("wo\t我\t9500\n"))
	typeKeys(e, "wo")
	assertTrue(t, !anyText(e.Candidates(), "我"))
}

func TestPinyinDedupWithWubi(t *testing.T) {
	e := createPinyinTestEngine()
	typeKeys(e, "wang")
	assertEq(t, countText(e.Candidates(), "王"), 1)
}

// ==================== z 临时拼音反查 ====================

func createTempPinyinEngine(codeHint bool) *InputEngine {
	cfg := DefaultConfig()
	cfg.AutoCommitFirstFive = true
	cfg.PinyinMixedEnabled = false
	cfg.CodeHint = codeHint
	e := NewInputEngine(dictFrom("a\t工\t9999\nvbg\t好\t10\nvb\t好\t10\ntgbg\t号\t10\negn\t毫\t10\nuwgn\t状\t10\n"), NewUserDict(), cfg)
	e.SetPinyinDict(dictFrom("hao\t好\t9000\nhao\t号\t8000\nhao\t毫\t7000\nzhuang\t状\t9000\nzhuang\t壮\t8000\n"))
	return e
}

func TestTempPinyinCandidatesAndHint(t *testing.T) {
	e := createTempPinyinEngine(true)
	typeKeys(e, "zhao")
	assertEq(t, texts(e), []string{"好", "号", "毫"})
	assertEq(t, hintOf(t, e, "好"), "vb")
	assertEq(t, hintOf(t, e, "号"), "tgbg")
	assertEq(t, e.Mode(), ModeChinese)
}

func TestTempPinyinHintEmptyWithoutWubiCode(t *testing.T) {
	e := createTempPinyinEngine(true)
	typeKeys(e, "zzhuang")
	assertEq(t, hintOf(t, e, "状"), "uwgn")
	assertEq(t, hintOf(t, e, "壮"), "")
}

func TestTempPinyinLongInputNoAutoCommit(t *testing.T) {
	for _, autoCommit := range []bool{true, false} {
		e := createTempPinyinEngine(true)
		e.SetConfig(true, autoCommit, 0, 0, 5, false)
		typeKeys(e, "zzhuang")
		assertEq(t, e.Buffer(), "zzhuang")
		assertEq(t, len(e.Candidates()), 2)
	}
}

func TestTempPinyinNoMatchKeepsBufferNoEnglishNoBeep(t *testing.T) {
	for _, action := range []uint8{0, 1, 2} {
		e := createTempPinyinEngine(true)
		e.SetConfig(true, true, 0, action, 5, false)
		typeKeys(e, "zqxjkw")
		assertEq(t, e.Buffer(), "zqxjkw")
		assertEq(t, len(e.Candidates()), 0)
		assertEq(t, e.Mode(), ModeChinese)
		assertTrue(t, !e.TakeBeep())
		act(t, e.HandleSpace(), UpdateCandidates)
		assertEq(t, e.Buffer(), "zqxjkw")
	}
}

func TestTempPinyinSingleZNoEmptyCode(t *testing.T) {
	e := createTempPinyinEngine(true)
	e.HandleKey('z')
	assertEq(t, e.Buffer(), "z")
	assertEq(t, len(e.Candidates()), 0)
	assertEq(t, e.Mode(), ModeChinese)
	assertTrue(t, !e.TakeBeep())
}

func TestTempPinyinNonLeadingZStaysWildcard(t *testing.T) {
	e := createTempPinyinEngine(true)
	typeKeys(e, "az")
	assertEq(t, e.Buffer(), "az")
	assertEq(t, e.Mode(), ModeChinese)
	for _, c := range e.Candidates() {
		assertEq(t, len(c.Code), 2)
	}
}

func TestTempPinyinCommitReturnsToWubiAndSkipsLearning(t *testing.T) {
	e := createTempPinyinEngine(true)
	typeKeys(e, "zhao")
	act(t, e.HandleSpace(), Commit("好"))
	assertEq(t, e.Buffer(), "")
	assertEq(t, len(e.UserDict().Lookup("hao")), 0)
	assertEq(t, len(e.UserDict().Lookup("zhao")), 0)
	assertEq(t, len(e.UserDict().Lookup("vb")), 0)
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "工")
	e.HandleEscape()
	typeKeys(e, "zhao")
	act(t, e.HandleSemicolon(), Commit("号"))
	typeKeys(e, "zhao")
	act(t, e.HandleNumber(3), Commit("毫"))
	assertEq(t, len(e.UserDict().Lookup("hao")), 0)
	assertEq(t, len(e.UserDict().Lookup("zhao")), 0)
}

func TestTempPinyinUnaffectedByCodeHintOff(t *testing.T) {
	e := createTempPinyinEngine(false)
	typeKeys(e, "zhao")
	assertEq(t, len(e.Candidates()), 3)
	assertEq(t, hintOf(t, e, "好"), "vb")
	e.HandleBackspace()
	e.HandleBackspace()
	assertEq(t, e.Buffer(), "zh")
	assertEq(t, len(e.Candidates()), 3)
}

func TestTempPinyinBackspaceAndEscape(t *testing.T) {
	e := createTempPinyinEngine(true)
	typeKeys(e, "zhao")
	e.HandleBackspace()
	e.HandleBackspace()
	e.HandleBackspace()
	assertEq(t, e.Buffer(), "z")
	assertEq(t, len(e.Candidates()), 0)
	act(t, e.HandleBackspace(), Reset)
	typeKeys(e, "zhao")
	act(t, e.HandleEscape(), Reset)
	assertEq(t, e.Buffer(), "")
}

func TestTempPinyinIndependentOfWildcardSwitch(t *testing.T) {
	e := createTempPinyinEngine(true)
	e.config.WildcardZEnabled = false
	typeKeys(e, "zhao")
	assertEq(t, len(e.Candidates()), 3)
}

func TestRealDictNoPrematureTempEnglish(t *testing.T) {
	path := dataPath(t, "wubi86.txt")
	for _, codeHint := range []bool{true, false} {
		for _, commonCharsOnly := range []bool{false, true} {
			checkRealDictNoPrematureTempEnglish(t, path, codeHint, commonCharsOnly)
		}
	}
}

func checkRealDictNoPrematureTempEnglish(t *testing.T, path string, codeHint, commonCharsOnly bool) {
	t.Helper()
	d := NewDictEngine()
	if _, err := d.LoadFromFile(path); err != nil {
		t.Fatal(err)
	}
	content, err := readUTF8File(path)
	if err != nil {
		t.Fatal(err)
	}
	// 去重后的全部真前缀（字典序遍历，对应 Rust BTreeSet）
	prefixSet := map[string]struct{}{}
	total := 0
	for _, line := range rustLines(content) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		code, _, _ := strings.Cut(line, "\t")
		if code == "" {
			continue
		}
		total++
		for n := 1; n < len(code); n++ {
			prefixSet[code[:n]] = struct{}{}
		}
	}
	assertTrue(t, total > 1000)
	prefixes := make([]string, 0, len(prefixSet))
	for p := range prefixSet {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)

	cfg := DefaultConfig()
	cfg.CodeHint = codeHint
	cfg.CommonCharsOnly = commonCharsOnly
	e := NewInputEngine(d, NewUserDict(), cfg)
	var affected []string
	for _, prefix := range prefixes {
		// 退格回到与上一前缀的公共部分，只补敲差异键
		buf := e.Buffer()
		common := 0
		for common < len(buf) && common < len(prefix) && buf[common] == prefix[common] {
			common++
		}
		for len(e.Buffer()) > common {
			e.HandleBackspace()
		}
		for _, c := range prefix[common:] {
			e.HandleKey(c)
		}
		if e.Mode() == ModeTempEnglish {
			affected = append(affected, prefix)
			e.ResetInput()
		}
	}
	if len(affected) > 0 {
		t.Fatalf("code_hint=%v common_chars_only=%v 码表 %d 条、%d 个真前缀中 %d 个被误判空码，例: %v",
			codeHint, commonCharsOnly, total, len(prefixes), len(affected), affected[:min(len(affected), 10)])
	}
}

// ==================== 编码提示 / 逐码提示 ====================

func hintEngine(codeHint bool) *InputEngine {
	e := createTestEngine()
	e.SetCodeHint(codeHint)
	return e
}

func TestHintExactAndPrefix(t *testing.T) {
	e := hintEngine(true)
	e.HandleKey('a')
	assertEq(t, hintOf(t, e, "工"), "")
	assertEq(t, hintOf(t, e, "式"), "a")
	assertEq(t, hintOf(t, e, "芝"), "ad")
	e.HandleKey('a')
	assertEq(t, hintOf(t, e, "式"), "")
	assertEq(t, hintOf(t, e, "芝"), "d")
	e.HandleKey('d')
	assertEq(t, hintOf(t, e, "芽"), "k")
}

func TestHintUserDict(t *testing.T) {
	e := hintEngine(true)
	e.AddUserWord("a", "自")
	e.HandleKey('a')
	assertEq(t, hintOf(t, e, "自"), "")
	assertTrue(t, e.Candidates()[0].IsUser)
	assertEq(t, hintOf(t, e, "式"), "a")
}

func TestHintWildcardGivesFullCode(t *testing.T) {
	e := hintEngine(true)
	typeKeys(e, "az")
	assertEq(t, hintOf(t, e, "式"), "aa")
	assertEq(t, hintOf(t, e, "节"), "ab")
}

func TestCodeHintOffOnlyExact(t *testing.T) {
	e := hintEngine(false)
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"工"})
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"式"})
	on := hintEngine(true)
	on.HandleKey('a')
	assertTrue(t, len(on.Candidates()) > 1)
}

func TestCodeHintOffWildcardStillWorks(t *testing.T) {
	e := hintEngine(false)
	typeKeys(e, "az")
	assertTrue(t, anyText(e.Candidates(), "式"))
}

func TestCodeHintOffMidPrefixNotEmptyCode(t *testing.T) {
	e := hintEngine(false)
	typeKeys(e, "abc")
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "abc")
	assertEq(t, len(e.Candidates()), 0)
	act(t, e.HandleSpace(), UpdateCandidates)
	act(t, e.HandleNumber(1), UpdateCandidates)
	assertEq(t, e.Buffer(), "abc")
	act(t, e.HandleKey('n'), Commit("苦"))
}

func TestCodeHintOffTrueEmptyCodeStillTempEnglish(t *testing.T) {
	e := hintEngine(false)
	e.HandleKey('x')
	assertEq(t, e.Mode(), ModeTempEnglish)
}

func TestCodeHintOffFourCodeZeroMatchRejectedLikeOn(t *testing.T) {
	for _, hint := range []bool{true, false} {
		e := hintEngine(hint)
		e.SetConfig(true, true, 0, 2, 5, false)
		typeKeys(e, "abc")
		e.HandleKey('x')
		assertEq(t, e.Buffer(), "abc", "code_hint=", hint)
		assertEq(t, e.Mode(), ModeChinese)
	}
}

func TestUniqueFourAutoCommitSameBothConfigs(t *testing.T) {
	for _, hint := range []bool{true, false} {
		e := hintEngine(hint)
		typeKeys(e, "ggl")
		act(t, e.HandleKey('f'), Commit("王"), "code_hint=", hint)
	}
	for _, hint := range []bool{true, false} {
		cfg := DefaultConfig()
		cfg.CodeHint = hint
		e := NewInputEngine(dictFrom("abcd\t甲\t100\nabcde\t乙\t100\n"), NewUserDict(), cfg)
		typeKeys(e, "abc")
		act(t, e.HandleKey('d'), UpdateCandidates, "code_hint=", hint)
		assertEq(t, e.Buffer(), "abcd")
	}
}

// ==================== 繁体输出 / 仅常用字 ====================

func charsetEngine() *InputEngine {
	return NewInputEngine(dictFrom("a\t国\t9000\na\t龘\t8000\nb\t汉语\t9000\nc\t龘龘\t9000\nffff\t龘\t9000\n"+
		"gggg\t王\t9000\ngggg\t龘\t8000\nhhhh\t龘\t9000\nhhhh\t国\t8000\n"), NewUserDict(), DefaultConfig())
}

func TestTraditionalOutputCharPhraseAndUnknown(t *testing.T) {
	e := charsetEngine()
	assertTrue(t, !e.Traditional())
	assertTrue(t, e.ToggleTraditional())
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"国", "龘"})
	assertEq(t, e.OutputText("国"), "國")
	assertEq(t, e.OutputText("龘"), "龘")
	act(t, e.HandleSpace(), Commit("國"))
	e.HandleKey('b')
	assertEq(t, e.OutputText("汉语"), "漢語")
	act(t, e.HandleSpace(), Commit("漢語"))
}

func TestTraditionalOffUnchanged(t *testing.T) {
	e := charsetEngine()
	e.HandleKey('a')
	act(t, e.HandleSpace(), Commit("国"))
}

func TestTraditionalCommitPaths(t *testing.T) {
	e := charsetEngine()
	e.SetTraditional(true)
	typeKeys(e, "gggg")
	act(t, e.HandleNumber(1), Commit("王"))
	e.HandleKey('a')
	act(t, e.HandlePunctuation(','), Commit("國，"))
	e.HandleKey('a')
	act(t, e.HandleSemicolon(), Commit("龘"))
	e = charsetEngine()
	e.SetTraditional(true)
	e.SetCommonCharsOnly(true)
	act(t, typeLast(e, "hhhh"), Commit("國"))
}

func TestTraditionalDoesNotAffectLearningOrBuffers(t *testing.T) {
	e := charsetEngine()
	e.SetTraditional(true)
	e.AddUserWord("a", "国")
	e.HandleKey('a')
	assertTrue(t, e.Candidates()[0].IsUser)
	assertEq(t, e.Candidates()[0].Text, "国")
	act(t, e.HandleSpace(), Commit("國"))
	var stored []string
	for _, u := range e.UserDict().Lookup("a") {
		stored = append(stored, u.Text)
	}
	assertTrue(t, strings.Contains(strings.Join(stored, ","), "国"))
	assertTrue(t, !strings.Contains(strings.Join(stored, ","), "國"))
	e.HandleKey('a')
	assertEq(t, e.Buffer(), "a")
	e.HandleUppercase('X')
	assertEq(t, e.Buffer(), "aX")
}

func TestTraditionalPinyinCandidates(t *testing.T) {
	e := createTempPinyinEngine(true)
	e.SetTraditional(true)
	typeKeys(e, "zzhuang")
	assertEq(t, texts(e), []string{"状", "壮"})
	act(t, e.HandleSpace(), Commit("狀"))
}

func TestCommonCharsFilterSingleAndPhrase(t *testing.T) {
	e := charsetEngine()
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"国", "龘"})
	e.ResetInput()
	e.SetCommonCharsOnly(true)
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"国"})
	e.ResetInput()
	e.HandleKey('c')
	assertEq(t, len(e.Candidates()), 0)
	e.ResetInput()
	e.HandleKey('b')
	assertEq(t, texts(e), []string{"汉语"})
}

func TestCommonCharsOffUnchanged(t *testing.T) {
	e := charsetEngine()
	e.SetCommonCharsOnly(true)
	e.SetCommonCharsOnly(false)
	e.HandleKey('c')
	assertEq(t, texts(e), []string{"龘龘"})
}

func TestCommonCharsUniqueFourUsesVisibleCandidates(t *testing.T) {
	e := charsetEngine()
	e.SetCommonCharsOnly(true)
	act(t, typeLast(e, "gggg"), Commit("王"))
	e = charsetEngine()
	typeKeys(e, "gggg")
	assertEq(t, len(e.Candidates()), 2)
	e = charsetEngine()
	e.SetCommonCharsOnly(true)
	act(t, typeLast(e, "hhhh"), Commit("国"))
}

func TestCommonCharsAllFilteredIsNotEmptyCode(t *testing.T) {
	e := charsetEngine()
	e.SetCommonCharsOnly(true)
	typeKeys(e, "ffff")
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "ffff")
	assertEq(t, len(e.Candidates()), 0)
	e.HandleBackspace()
	assertEq(t, e.Mode(), ModeChinese)
	assertEq(t, e.Buffer(), "fff")
}

func TestSymbolCodePrefixNotEmptyCode(t *testing.T) {
	e := NewInputEngine(dictFrom("c\t又\t100\ncojp\tア\t880\n"), NewUserDict(), DefaultConfig())
	typeKeys(e, "c")
	assertEq(t, texts(e), []string{"又"})
	for _, c := range []struct {
		key rune
		buf string
	}{{'o', "co"}, {'j', "coj"}} {
		e.HandleKey(c.key)
		assertEq(t, e.Mode(), ModeChinese)
		assertEq(t, e.Buffer(), c.buf)
		assertEq(t, len(e.Candidates()), 0)
	}
	act(t, e.HandleKey('p'), Commit("ア"))
}

func TestCommonCharsFiltersTempPinyin(t *testing.T) {
	e := NewInputEngine(dictFrom("a\t工\t9999\n"), NewUserDict(), DefaultConfig())
	e.SetPinyinDict(dictFrom("wang\t王\t9000\nwang\t龘\t8000\n"))
	e.SetCommonCharsOnly(true)
	typeKeys(e, "zwang")
	assertEq(t, texts(e), []string{"王"})
}

func TestTraditionalAndCommonCharsTogether(t *testing.T) {
	e := charsetEngine()
	e.SetTraditional(true)
	e.SetCommonCharsOnly(true)
	e.HandleKey('a')
	assertEq(t, texts(e), []string{"国"})
	act(t, e.HandleSpace(), Commit("國"))
	e.HandleKey('b')
	act(t, e.HandleSpace(), Commit("漢語"))
}

// ==================== 自造词 / 自动造词 ====================

func TestCustomWordCandidatesPrefixHintAndDedup(t *testing.T) {
	e := createTestEngine()
	e.userDict.AddCustom("aadk", "自造", 500)
	// 与码表同码同词：不重复出现
	e.userDict.AddCustom("ab", "节", 500)
	e.HandleKey('a')
	assertEq(t, countText(e.candidates, "节"), 1)
	assertEq(t, e.Candidates()[0].Text, "工")
	e.HandleKey('a')
	assertEq(t, e.Candidates()[0].Text, "式")
	assertEq(t, hintOf(t, e, "自造"), "dk")
	e.HandleKey('d')
	assertEq(t, hintOf(t, e, "自造"), "k")
	e.HandleKey('k')
	assertEq(t, e.Candidates()[0].Text, "自造")
	assertEq(t, hintOf(t, e, "自造"), "")
	e.HandleEscape()
	typeKeys(e, "ab")
	assertEq(t, countText(e.candidates, "节"), 1)
}

func TestCustomOnlyCodePrefixNotEmptyCode(t *testing.T) {
	for _, codeHint := range []bool{true, false} {
		e := hintEngine(codeHint)
		e.userDict.AddCustom("xyuv", "自造", 500)
		for _, k := range "xyu" {
			e.HandleKey(k)
			assertEq(t, e.Mode(), ModeChinese, "code_hint=", codeHint)
		}
		assertEq(t, e.Buffer(), "xyu")
		act(t, e.HandleKey('v'), Commit("自造"))
		e.HandleKey('x')
		e.HandleKey('q')
		assertEq(t, e.Mode(), ModeTempEnglish)
	}
}

func TestCustomWordCountsForUniqueFour(t *testing.T) {
	e := createTestEngine()
	e.userDict.AddCustom("abcn", "苦瓜", 500)
	typeKeys(e, "abcn")
	assertEq(t, e.Buffer(), "abcn")
	assertEq(t, len(e.Candidates()), 2)
}

func phraseEngine(autoPhrase bool) *InputEngine {
	cfg := DefaultConfig()
	cfg.AutoPhrase = autoPhrase
	e := NewInputEngine(dictFrom("jfwk\t晗\t10\nagnt\t戈\t10\nagnt\t戋\t5\nlgyi\t国\t10\nygkg\t语\t10\n"+
		"gghg\t五\t10\nttfn\t笔\t10\ngtgt\t五笔\t10\n"), NewUserDict(), cfg)
	e.SetPinyinDict(dictFrom("ge\t戈\t9000\n"))
	return e
}

// typeHange 逐字打出「晗戈」：晗经四码唯一自动上屏，戈经空格选首选
func typeHange(t *testing.T, e *InputEngine) {
	t.Helper()
	act(t, typeLast(e, "jfwk"), Commit("晗"))
	typeKeys(e, "agnt")
	act(t, e.HandleSpace(), Commit("戈"))
}

func TestAddCustomWordAPI(t *testing.T) {
	e := phraseEngine(false)
	code, ok := e.PreviewWordCode("晗戈")
	assertTrue(t, ok && code == "jfag")
	code, err := e.AddCustomWord("晗戈")
	assertTrue(t, err == nil && code == "jfag")
	_, err = e.AddCustomWord("晗戈")
	assertEq(t, err, error(ErrExists))
	_, err = e.AddCustomWord("五笔")
	assertEq(t, err, error(ErrExists))
	_, err = e.AddCustomWord("晗")
	assertEq(t, err, error(ErrExists))
	_, err = e.AddCustomWord("晗龘")
	assertEq(t, err, error(ErrUnencodable))
	_, err = e.AddCustomWord("晗A")
	assertEq(t, err, error(ErrUnencodable))
	act(t, typeLast(e, "jfag"), Commit("晗戈"))
	assertTrue(t, e.RemoveCustomWord("晗戈", "jfag"))
	assertEq(t, len(e.CustomWords()), 0)
}

func TestAutoPhraseOnSecondOccurrence(t *testing.T) {
	e := phraseEngine(true)
	typeHange(t, e)
	assertEq(t, len(e.CustomWords()), 0)
	e.HandleEnter() // 打断（空编码回车）
	typeHange(t, e)
	assertEq(t, e.CustomWords(), []CustomWord{{"晗戈", "jfag"}})
	act(t, typeLast(e, "jfag"), Commit("晗戈"))
}

func TestAutoPhraseInterruptedNotAdded(t *testing.T) {
	e := phraseEngine(true)
	for i := 0; i < 3; i++ {
		act(t, typeLast(e, "jfwk"), Commit("晗"))
		e.HandleBackspace() // 空编码退格：打断
		typeKeys(e, "agnt")
		e.HandleSpace()
		act(t, e.HandlePunctuation(','), Commit("，"))
	}
	// 标点顶字：上屏的字计入，但标点之后打断
	for i := 0; i < 2; i++ {
		typeKeys(e, "jfwk")
		typeKeys(e, "agnt")
		e.HandlePunctuation(',')
	}
	assertEq(t, e.CustomWords(), []CustomWord{{"晗戈", "jfag"}})
	// 多字词上屏同样打断
	e = phraseEngine(true)
	for i := 0; i < 2; i++ {
		typeKeys(e, "jfwk")
		typeKeys(e, "gtgt")
		e.HandleSpace()
		typeKeys(e, "agnt")
		e.HandleSpace()
		e.HandleEscape()
	}
	assertEq(t, len(e.CustomWords()), 0)
}

func TestAutoPhraseOffAndDictWordNotAdded(t *testing.T) {
	e := phraseEngine(false)
	for i := 0; i < 3; i++ {
		typeHange(t, e)
		e.HandleEscape()
	}
	assertEq(t, len(e.CustomWords()), 0)
	e = phraseEngine(true)
	for i := 0; i < 3; i++ {
		typeKeys(e, "gghg")
		typeKeys(e, "ttfn")
		e.HandleEscape()
	}
	assertEq(t, len(e.CustomWords()), 0)
	e = phraseEngine(true)
	typeHange(t, e)
	e.SetAutoPhrase(false)
	e.SetAutoPhrase(true)
	e.HandleEscape()
	typeHange(t, e)
	assertEq(t, len(e.CustomWords()), 0)
}

func TestAutoPhraseSkipsTempPinyin(t *testing.T) {
	e := phraseEngine(true)
	for i := 0; i < 3; i++ {
		typeKeys(e, "jfwk")
		typeKeys(e, "zge")
		act(t, e.HandleSpace(), Commit("戈"))
		e.HandleEscape()
	}
	assertEq(t, len(e.CustomWords()), 0)
}

func TestAutoPhraseRecordsSimplifiedWhenTraditional(t *testing.T) {
	e := phraseEngine(true)
	e.SetTraditional(true)
	for i := 0; i < 2; i++ {
		act(t, typeLast(e, "lgyi"), Commit("國"))
		act(t, typeLast(e, "ygkg"), Commit("語"))
		e.HandleEscape()
	}
	assertEq(t, e.CustomWords(), []CustomWord{{"国语", "lgyg"}})
}

// ==================== 词语联想 ====================

func assocEngine() *InputEngine {
	e := NewInputEngine(dictFrom(`a	中	9000
aa	中国	8000
aab	中华人民共和国	3000
ab	中间	7000
aac	中国人	6000
b	国	9000
bb	国家	8000
c	人	9000
gggg	王	9000
dddd	大	9000
dddd	犬	8000
d	大	5000
da	大家	4900
db	大人	4800
dc	大国	4700
dd	大中	4600
de	大王	4500
df	大鹏	4400
`), NewUserDict(), DefaultConfig())
	e.SetPinyinDict(dictFrom("zhong\t中\t9000\n"))
	return e
}

// applyOp 按操作串驱动引擎（k:字母 / upper:大写 / num:数字 / punct:标点 / space / bs / esc / enter / semi / quote / next / prev）
func applyOp(e *InputEngine, op string) EngineAction {
	name, argStr, _ := strings.Cut(op, ":")
	var arg rune
	for _, r := range argStr {
		arg = r
		break
	}
	switch name {
	case "k":
		return e.HandleKey(arg)
	case "upper":
		return e.HandleUppercase(arg)
	case "num":
		return e.HandleNumber(int(arg - '0'))
	case "punct":
		return e.HandlePunctuation(arg)
	case "space":
		if a, ok := e.HandleSpaceForTempEnglish(); ok {
			return a
		}
		return e.HandleSpace()
	case "bs":
		return e.HandleBackspace()
	case "esc":
		return e.HandleEscape()
	case "enter":
		return e.HandleEnter()
	case "semi":
		return e.HandleSemicolon()
	case "quote":
		return e.HandleQuote()
	case "next":
		return e.NextPage()
	case "prev":
		return e.PrevPage()
	}
	panic("unknown op " + name)
}

// runTrace 每步记录：动作 | 缓冲 | 模式 | 当前页候选（输出形式）| beep
func runTrace(e *InputEngine, ops []string) []string {
	var out []string
	for _, op := range ops {
		action := applyOp(e, op)
		var cands []string
		for _, c := range e.Candidates() {
			cands = append(cands, e.OutputText(c.Text))
		}
		beep := e.TakeBeep()
		out = append(out, fmt.Sprintf("%s => %v | %s | %v | %s | %v", op, action, e.Buffer(), e.Mode(), strings.Join(cands, ","), beep))
	}
	return out
}

var regressionOps = []string{
	"k:a", "space", "k:a", "num:2",
	"k:g", "k:g", "k:g", "k:g",
	"k:d", "k:d", "k:d", "k:d", "k:a",
	"punct:,",
	"space", "num:3", "punct:.", "punct:.",
	"k:d", "next", "next", "prev", "next", "num:2",
	"bs", "k:a", "k:a", "bs", "bs",
	"semi", "k:h", "k:i", "space",
	"k:z", "k:z", "k:h", "k:o", "k:n", "k:g", "space",
	"upper:H", "k:i", "enter",
	"k:a", "quote", "k:a", "semi",
	"esc", "enter", "k:a", "enter", "num:0", "quote", "k:b", "k:b", "esc",
	"k:q", "k:q", "space",
}

var regressionExpected = []string{
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"space => Commit(\"中\") |  | Chinese |  | false",
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"num:2 => Commit(\"中国\") |  | Chinese |  | false",
	"k:g => UpdateCandidates | g | Chinese | 王 | false",
	"k:g => UpdateCandidates | gg | Chinese | 王 | false",
	"k:g => UpdateCandidates | ggg | Chinese | 王 | false",
	"k:g => Commit(\"王\") |  | Chinese |  | false",
	"k:d => UpdateCandidates | d | Chinese | 大,大家,大人,大国,大中 | false",
	"k:d => UpdateCandidates | dd | Chinese | 大中,大,犬 | false",
	"k:d => UpdateCandidates | ddd | Chinese | 大,犬 | false",
	"k:d => UpdateCandidates | dddd | Chinese | 大,犬 | false",
	"k:a => Commit(\"大\") | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"punct:, => Commit(\"中，\") |  | Chinese |  | false",
	"space => Unhandled |  | Chinese |  | false",
	"num:3 => Unhandled |  | Chinese |  | false",
	"punct:. => Commit(\".\") |  | Chinese |  | false",
	"punct:. => Commit(\"。\") |  | Chinese |  | false",
	"k:d => UpdateCandidates | d | Chinese | 大,大家,大人,大国,大中 | false",
	"next => UpdateCandidates | d | Chinese | 大王,大鹏,大,犬 | false",
	"next => Unhandled | d | Chinese | 大王,大鹏,大,犬 | false",
	"prev => UpdateCandidates | d | Chinese | 大,大家,大人,大国,大中 | false",
	"next => UpdateCandidates | d | Chinese | 大王,大鹏,大,犬 | false",
	"num:2 => Commit(\"大鹏\") |  | Chinese |  | false",
	"bs => Unhandled |  | Chinese |  | false",
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"k:a => UpdateCandidates | aa | Chinese | 中国,中国人,中华人民共和国 | false",
	"bs => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"bs => Reset |  | Chinese |  | false",
	"semi => UpdateCandidates |  | TempEnglish |  | false",
	"k:h => UpdateCandidates | h | TempEnglish |  | false",
	"k:i => UpdateCandidates | hi | TempEnglish |  | false",
	"space => Commit(\"hi\") |  | Chinese |  | false",
	"k:z => UpdateCandidates | z | Chinese |  | false",
	"k:z => UpdateCandidates | zz | Chinese | 中 | false",
	"k:h => UpdateCandidates | zzh | Chinese | 中 | false",
	"k:o => UpdateCandidates | zzho | Chinese | 中 | false",
	"k:n => UpdateCandidates | zzhon | Chinese | 中 | false",
	"k:g => UpdateCandidates | zzhong | Chinese | 中 | false",
	"space => Commit(\"中\") |  | Chinese |  | false",
	"upper:H => UpdateCandidates | H | TempEnglish |  | false",
	"k:i => UpdateCandidates | Hi | TempEnglish |  | false",
	"enter => Commit(\"Hi\") |  | Chinese |  | false",
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"quote => Commit(\"中间\") |  | Chinese |  | false",
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"semi => Commit(\"中国\") |  | Chinese |  | false",
	"esc => Unhandled |  | Chinese |  | false",
	"enter => Unhandled |  | Chinese |  | false",
	"k:a => UpdateCandidates | a | Chinese | 中,中国,中间,中国人,中华人民共和国 | false",
	"enter => Commit(\"a\") |  | Chinese |  | false",
	"num:0 => Unhandled |  | Chinese |  | false",
	"quote => Commit(\"‘\") |  | Chinese |  | false",
	"k:b => UpdateCandidates | b | Chinese | 国,国家 | false",
	"k:b => UpdateCandidates | bb | Chinese | 国家 | false",
	"esc => Reset |  | Chinese |  | false",
	"k:q => UpdateCandidates | q | TempEnglish |  | false",
	"k:q => UpdateCandidates | qq | TempEnglish |  | false",
	"space => Commit(\"qq\") |  | Chinese |  | false",
}

func TestAssociationOffRegressionTrace(t *testing.T) {
	assertEq(t, runTrace(assocEngine(), regressionOps), regressionExpected)
	e := assocEngine()
	e.SetAssociation(true)
	e.SetAssociation(false)
	assertEq(t, runTrace(e, regressionOps), regressionExpected)
}

func assocOn() *InputEngine {
	e := assocEngine()
	e.SetAssociation(true)
	return e
}

func commitZhong(t *testing.T, e *InputEngine) {
	t.Helper()
	e.HandleKey('a')
	act(t, e.HandleSpace(), Commit("中"))
}

func TestAssociationTriggerAndSelect(t *testing.T) {
	e := assocOn()
	commitZhong(t, e)
	assertTrue(t, e.IsAssociating())
	assertEq(t, e.Buffer(), "")
	assertEq(t, texts(e), []string{"国", "间", "国人", "华人民共和国"})
	for _, c := range e.Candidates() {
		assertTrue(t, c.Hint == "" && c.Code == "")
	}
	act(t, e.HandleNumber(2), Commit("间"))
	assertTrue(t, !e.IsAssociating())
	assertEq(t, len(e.Candidates()), 0)
	act(t, typeLast(e, "gggg"), Commit("王"))
	assertTrue(t, !e.IsAssociating())
	e.dict.AddEntry("hhhh", "中", 10)
	act(t, typeLast(e, "hhhh"), Commit("中"))
	assertTrue(t, e.IsAssociating())
	e.HandleKey('a')
	act(t, e.HandleQuote(), Commit("中间"))
	assertTrue(t, !e.IsAssociating())
	e.HandleKey('a')
	act(t, e.HandleSemicolon(), Commit("中国"))
	assertEq(t, texts(e), []string{"人"})
}

func TestAssociationContinuous(t *testing.T) {
	e := assocOn()
	commitZhong(t, e)
	act(t, e.HandleNumber(1), Commit("国"))
	assertTrue(t, e.IsAssociating())
	assertEq(t, texts(e), []string{"人"})
	act(t, e.HandleNumber(1), Commit("人"))
	assertTrue(t, !e.IsAssociating())
}

func TestAssociationNumberOutOfPageIsPlainDigit(t *testing.T) {
	for _, num := range []int{5, 9, 0} {
		e := assocOn()
		commitZhong(t, e)
		act(t, e.HandleNumber(num), Unhandled)
		assertTrue(t, !e.IsAssociating())
		assertEq(t, len(e.Candidates()), 0)
		act(t, e.HandlePunctuation('.'), Commit("."))
	}
	e := assocOn()
	commitZhong(t, e)
	e.HandleNumber(2)
	act(t, e.HandlePunctuation('.'), Commit("。"))
}

func TestAssociationOtherKeysSameAsOff(t *testing.T) {
	keys := []string{"k:a", "k:q", "space", "punct:,", "punct:.", "bs", "enter", "semi", "quote", "upper:H", "num:0", "next", "prev"}
	for _, fullWidth := range []bool{false, true} {
		for _, key := range keys {
			ops := []string{"k:a", "space", key, "k:b", "k:i", "space", "esc"}
			off := assocEngine()
			on := assocOn()
			if fullWidth {
				off.ToggleFullWidth()
				on.ToggleFullWidth()
			}
			tOff := runTrace(off, ops)
			tOn := runTrace(on, ops)
			assertEq(t, tOff[2:], tOn[2:], "key=", key, "full_width=", fullWidth)
			assertTrue(t, !on.IsAssociating())
		}
	}
}

func TestAssociationEscapeOnlyCancels(t *testing.T) {
	e := assocOn()
	commitZhong(t, e)
	act(t, e.HandleEscape(), Reset)
	assertTrue(t, !e.IsAssociating())
	assertEq(t, len(e.Candidates()), 0)
	act(t, e.HandleEscape(), Unhandled)
	commitZhong(t, e)
	e.ToggleMode()
	assertTrue(t, !e.IsAssociating())
	e.ToggleMode()
	commitZhong(t, e)
	e.ResetInput()
	assertTrue(t, !e.IsAssociating())
	commitZhong(t, e)
	e.SetAssociation(false)
	assertTrue(t, !e.IsAssociating())
	assertEq(t, len(e.Candidates()), 0)
	e.HandleKey('a')
	e.HandleSpace()
	assertTrue(t, !e.IsAssociating())
}

func TestAssociationPaging(t *testing.T) {
	e := assocOn()
	e.HandleKey('d')
	act(t, e.HandleSpace(), Commit("大"))
	assertEq(t, texts(e), []string{"家", "人", "国", "中", "王"})
	act(t, e.PrevPage(), Unhandled)
	assertTrue(t, !e.IsAssociating())
	e.HandleKey('d')
	e.HandleSpace()
	act(t, e.NextPage(), UpdateCandidates)
	assertEq(t, texts(e), []string{"鹏"})
	act(t, e.HandleNumber(1), Commit("鹏"))
	e.HandleKey('d')
	e.HandleSpace()
	e.NextPage()
	act(t, e.PrevPage(), UpdateCandidates)
	act(t, e.HandleNumber(2), Commit("人"))
	e.HandleKey('d')
	e.HandleSpace()
	e.NextPage()
	act(t, e.NextPage(), Unhandled)
	assertTrue(t, !e.IsAssociating())
}

func TestAssociationNotTriggered(t *testing.T) {
	e := assocOn()
	e.HandleKey('a')
	act(t, e.HandlePunctuation(','), Commit("中，"))
	assertTrue(t, !e.IsAssociating())
	typeKeys(e, "zzhong")
	act(t, e.HandleSpace(), Commit("中"))
	assertTrue(t, !e.IsAssociating())
	e.HandleSemicolon()
	typeKeys(e, "hi")
	act(t, spaceTemp(t, e), Commit("hi"))
	assertTrue(t, !e.IsAssociating())
	typeKeys(e, "dddd")
	act(t, e.HandleKey('a'), Commit("大"))
	assertTrue(t, !e.IsAssociating())
	assertEq(t, e.Buffer(), "a")
	e.HandleEscape()
	e.dict.AddEntry("x", "中a", 1)
	e.dict.AddEntry("xx", "中ab", 1)
	e.HandleKey('x')
	e.HandleSpace()
	assertTrue(t, !e.IsAssociating())
}

func TestAssociationTraditionalAndCommonChars(t *testing.T) {
	e := assocOn()
	e.SetTraditional(true)
	e.HandleKey('a')
	act(t, e.HandleSpace(), Commit("中"))
	var shown []string
	for _, c := range e.Candidates() {
		shown = append(shown, e.OutputText(c.Text))
	}
	assertEq(t, shown, []string{"國", "間", "國人", "華人民共和國"})
	act(t, e.HandleNumber(1), Commit("國"))
	assertEq(t, texts(e), []string{"人"})

	e = assocOn()
	e.dict.AddEntry("ae", "中龘", 100)
	commitZhong(t, e)
	assertEq(t, texts(e), []string{"国", "间", "国人", "华人民共和国", "龘"})
	e.SetCommonCharsOnly(true)
	e.HandleEscape()
	commitZhong(t, e)
	assertEq(t, texts(e), []string{"国", "间", "国人", "华人民共和国"})
}

func TestAssociationNoLearningAndBreaksAutoPhrase(t *testing.T) {
	e := assocOn()
	e.SetAutoPhrase(true)
	commitZhong(t, e)
	assertEq(t, e.phraseSeq, []string{"中"})
	before := e.UserDict().EntryCount()
	e.HandleNumber(1)
	assertEq(t, e.UserDict().EntryCount(), before)
	assertEq(t, len(e.UserDict().Lookup("")), 0)
	assertEq(t, len(e.phraseSeq), 0)
}

func TestAssociationCustomWords(t *testing.T) {
	e := assocOn()
	e.userDict.AddCustom("akto", "中秋", 500)
	// 与码表重复的自造词去重
	e.userDict.AddCustom("akgh", "中国", 500)
	commitZhong(t, e)
	assertEq(t, texts(e), []string{"国", "间", "国人", "华人民共和国", "秋"})
	act(t, e.HandleNumber(5), Commit("秋"))
	assertTrue(t, e.RemoveCustomWord("中秋", "akto"))
	commitZhong(t, e)
	assertEq(t, texts(e), []string{"国", "间", "国人", "华人民共和国"})
	e.HandleEscape()
	e.userDict.AddCustom("akgl", "中国龙舟", 500)
	commitZhong(t, e)
	assertTrue(t, strings.Contains(strings.Join(texts(e), ","), "国龙舟"))
	e.HandleEscape()
	act(t, typeLast(e, "akgl"), Commit("中国龙舟"))
	assertTrue(t, !e.IsAssociating())
}
