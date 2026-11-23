// 对应 src/ffi.rs 的测试（引擎语义部分）
package hangewubi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func installTestEngine(s *Session) {
	s.engine = NewInputEngine(dictFrom("a\t工\t9999\nab\t节\t4000\n"), NewUserDict(), DefaultConfig())
}

func clearEngine(s *Session) {
	s.engine = nil
	s.initKey = nil
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSetChinesePunctRoundtrip(t *testing.T) {
	s := NewSession()
	installTestEngine(s)
	assertTrue(t, s.GetChinesePunct(), "默认中文标点")
	s.SetChinesePunct(false)
	assertTrue(t, !s.GetChinesePunct())
	s.SetChinesePunct(true)
	assertTrue(t, s.GetChinesePunct())
}

func TestHasPinyinFollowsPinyinFilePresence(t *testing.T) {
	s := NewSession()
	assertTrue(t, !s.HasPinyin(), "未初始化应为 false")

	dir := t.TempDir()
	wubi := filepath.Join(dir, "wubi.txt")
	writeFile(t, wubi, "a\t工\t9999\nzb\t子\t5000\n")
	pinyin := filepath.Join(dir, "pinyin.txt")
	writeFile(t, pinyin, "zhao\t找\t9000\n")
	missing := filepath.Join(dir, "none.txt")

	// 拼音路径指向不存在的文件：静默降级
	assertEq(t, s.InitWithPinyin(&wubi, &missing), int64(2))
	assertTrue(t, !s.HasPinyin())
	s.HandleKey('z')
	s.HandleKey('b')
	list := s.GetCandidates()
	assertEq(t, list[0].Text, "子", "无拼音时 z 为万能键")

	clearEngine(s)
	assertEq(t, s.InitWithPinyin(&wubi, &pinyin), int64(2))
	assertTrue(t, s.HasPinyin())
	// 加载拼音后默认启用拼音混输
	assertTrue(t, s.engine.config.PinyinMixedEnabled)
}

// 对应 panic_does_not_escape_ffi_and_resets_engine 的引擎语义部分：恢复路径重置组合状态
func TestResetCompositionAfterPanic(t *testing.T) {
	s := NewSession()
	installTestEngine(s)
	s.HandleKey('a')
	assertTrue(t, s.engine.Buffer() != "")
	s.engine.HandleKey('b')
	s.engine.ToggleMode()
	s.ResetComposition()
	assertEq(t, s.engine.Buffer(), "")
	r := s.HandleKey('a')
	assertEq(t, r.Action, ActionUpdateCandidates)
	assertTrue(t, s.engine.Buffer() != "")
	assertEq(t, s.GetMode(), uint8(0))
	// 未初始化时调用无副作用
	NewSession().ResetComposition()
}

func TestRepeatedInitWithSamePathsKeepsEngineState(t *testing.T) {
	s := NewSession()
	dictPath := filepath.Join(t.TempDir(), "wubi.txt")
	writeFile(t, dictPath, "a\t工\t9999\nab\t节\t4000\n")

	first := s.Init(&dictPath)
	assertEq(t, first, int64(2))
	s.AddUserWord(ptr("xy"), ptr("自造"))
	assertEq(t, s.engine.UserDict().EntryCount(), 1)

	// 再次以相同参数初始化：返回相同词条数，用户词仍在
	assertEq(t, s.Init(&dictPath), first)
	assertEq(t, s.engine.UserDict().EntryCount(), 1)
	// 路径按组件比较：多余分隔符视为同一路径
	dup := filepath.Dir(dictPath) + "//wubi.txt"
	assertEq(t, s.Init(&dup), first)
	assertEq(t, s.engine.UserDict().EntryCount(), 1)
	// 不同参数（多了拼音路径）则重建
	assertEq(t, s.InitWithPinyin(&dictPath, ptr(filepath.Join(t.TempDir(), "none.txt"))), int64(2))
	assertEq(t, s.engine.UserDict().EntryCount(), 0)
	// 码表加载失败：返回 -1 且保留原引擎
	old := s.engine
	assertEq(t, s.Init(ptr(filepath.Join(t.TempDir(), "missing.txt"))), int64(-1))
	assertTrue(t, s.engine == old)
}

func TestAssociationFFIRoundtrip(t *testing.T) {
	s := NewSession()
	assertTrue(t, !s.IsAssociating())
	s.SetAssociation(true) // 未初始化：无效果

	s.engine = NewInputEngine(dictFrom("a\t中\t9\naa\t中国\t8\n"), NewUserDict(), DefaultConfig())

	// 默认关：上屏后不进入联想
	s.HandleKey('a')
	r := s.HandleSpace()
	assertEq(t, r.Action, ActionCommit)
	assertTrue(t, !s.IsAssociating())

	s.SetAssociation(true)
	s.HandleKey('a')
	s.HandleSpace()
	assertTrue(t, s.IsAssociating())
	assertEq(t, s.engine.Buffer(), "")
	list := s.GetCandidates()
	assertEq(t, list, []CandidateItem{{Text: "国", Code: ""}})
	_, ok := s.GetCandidateHint(0)
	assertTrue(t, !ok)
	assertEq(t, s.HandleEscape().Action, ActionReset)
	assertTrue(t, !s.IsAssociating())
}

func TestCustomWordFFIRoundtrip(t *testing.T) {
	s := NewSession()
	w := ptr("晗戈")
	// 引擎未初始化：安全默认值
	assertEq(t, s.AddCustomWord(w), int32(-1))
	_, ok := s.ListCustomWords()
	assertTrue(t, !ok)
	assertEq(t, s.AddCustomWord(nil), int32(-1))

	s.engine = NewInputEngine(dictFrom("jfwk\t晗\t1\nagnt\t戈\t1\na\t工\t1\naaaa\t工\t1\n"), NewUserDict(), DefaultConfig())

	code, ok := s.PreviewWordCode(w)
	assertTrue(t, ok && code == "jfag")
	bad := ptr("晗x")
	_, ok = s.PreviewWordCode(bad)
	assertTrue(t, !ok)
	js, ok := s.ListCustomWords()
	assertTrue(t, ok && js == "[]")

	assertEq(t, s.AddCustomWord(w), int32(0))
	assertEq(t, s.AddCustomWord(w), int32(2))
	assertEq(t, s.AddCustomWord(bad), int32(1))
	assertEq(t, s.AddCustomWord(ptr("工")), int32(2))

	js, _ = s.ListCustomWords()
	var v []map[string]string
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatal(err)
	}
	assertEq(t, v, []map[string]string{{"text": "晗戈", "code": "jfag"}})
	// 与 Rust serde_json 逐字节一致（Value 对象键按字典序）
	assertEq(t, js, `[{"code":"jfag","text":"晗戈"}]`)

	assertTrue(t, s.RemoveCustomWord(w, ptr("jfag")))
	assertTrue(t, !s.RemoveCustomWord(w, ptr("jfag")))
	js, _ = s.ListCustomWords()
	assertEq(t, js, "[]")
}

// ==================== Go 版新增：未初始化默认值与参数处理 ====================

func TestUninitializedDefaults(t *testing.T) {
	s := NewSession()
	u := Result{Action: ActionUnhandled}
	for _, r := range []Result{
		s.HandleKey('a'), s.HandleSpace(), s.HandleNumber(1), s.HandleBackspace(), s.HandleEscape(),
		s.HandleEnter(), s.HandlePunctuation(','), s.HandleSemicolon(), s.HandleQuote(), s.NextPage(), s.PrevPage(),
	} {
		assertEq(t, r, u)
	}
	s.ToggleMode()
	assertTrue(t, s.ToggleChinesePunct())
	assertTrue(t, s.GetChinesePunct())
	s.SetChinesePunct(false)
	assertTrue(t, !s.ToggleFullWidth())
	assertTrue(t, !s.GetFullWidth())
	assertTrue(t, !s.ToggleTraditional())
	s.SetTraditional(true)
	assertTrue(t, !s.GetTraditional())
	assertTrue(t, !s.TakeBeep())
	assertEq(t, s.GetMode(), uint8(0))
	_, ok := s.GetBuffer()
	assertTrue(t, !ok)
	assertEq(t, len(s.GetCandidates()), 0)
	_, ok = s.GetCandidateHint(0)
	assertTrue(t, !ok)
	s.SetCodeHint(false)
	s.SetCommonCharsOnly(true)
	s.SetAutoPhrase(true)
	s.SetAssociation(true)
	assertTrue(t, !s.IsAssociating())
	s.BreakAutoPhrase()
	_, ok = s.PreviewWordCode(ptr("晗"))
	assertTrue(t, !ok)
	assertTrue(t, !s.RemoveCustomWord(ptr("a"), ptr("b")))
	s.SetConfig(true, true, 0, 0, 5, true)
	s.AddUserWord(ptr("a"), ptr("b"))
	assertTrue(t, !s.SaveUserDict(ptr(filepath.Join(t.TempDir(), "u.json"))))
	assertTrue(t, !s.LoadUserDict(ptr(filepath.Join(t.TempDir(), "u.json"))))
	assertTrue(t, !s.HasPinyin())
	assertTrue(t, s.Engine() == nil)
}

func TestSessionArgsAndUserDictIO(t *testing.T) {
	s := NewSession()
	installTestEngine(s)
	// 大写走 HandleUppercase
	assertEq(t, s.HandleKey('H'), Result{Action: ActionUpdateCandidates})
	assertEq(t, s.GetMode(), uint8(2))
	buf, ok := s.GetBuffer()
	assertTrue(t, ok && buf == "H")
	// 临时英文中的 NUL 字节：缓冲 / 上屏文本按 CString::new 失败退化为空串
	s.HandleKey(0)
	buf, ok = s.GetBuffer()
	assertTrue(t, ok && buf == "")
	assertEq(t, s.HandleSpace(), Result{Action: ActionCommit, Text: ""})
	// 数字超出 0–9 原样透传（num=12 → 无编码数字，交给宿主）
	assertEq(t, s.HandleNumber(12), Result{Action: ActionUnhandled})
	// 候选与提示
	s.HandleKey('a')
	list := s.GetCandidates()
	assertEq(t, list, []CandidateItem{{Text: "工", Code: "a"}, {Text: "节", Code: "ab"}})
	_, ok = s.GetCandidateHint(0)
	assertTrue(t, !ok, "精确匹配无提示")
	hint, ok := s.GetCandidateHint(1)
	assertTrue(t, ok && hint == "b")
	_, ok = s.GetCandidateHint(2)
	assertTrue(t, !ok, "越界")
	s.SetTraditional(true)
	assertTrue(t, s.GetTraditional())
	s.HandleEscape()
	// 预览 / 造词 trim 首尾空白；NULL 参数
	assertEq(t, s.AddCustomWord(ptr("  　")), int32(1))
	s.AddUserWord(nil, ptr("x"))
	assertEq(t, s.engine.UserDict().EntryCount(), 0)
	// 保存 / 加载用户词典
	path := filepath.Join(t.TempDir(), "user_dict.json")
	s.AddUserWord(ptr("xy"), ptr("自造"))
	assertTrue(t, s.SaveUserDict(&path))
	assertTrue(t, !s.SaveUserDict(nil))
	installTestEngine(s)
	assertTrue(t, s.LoadUserDict(&path))
	assertEq(t, s.engine.UserDict().EntryCount(), 1)
	// 解析失败退化为空词典但仍返回 true
	writeFile(t, path, "not json")
	assertTrue(t, s.LoadUserDict(&path))
	assertEq(t, s.engine.UserDict().EntryCount(), 0)
	assertTrue(t, !s.LoadUserDict(nil))
	// SetConfig 钳制候选数
	s.SetConfig(true, true, 0, 0, 0, false)
	s.HandleKey('a')
	assertEq(t, len(s.GetCandidates()), 1)
}

func TestLossyUTF8LikeRust(t *testing.T) {
	cases := [][2]string{
		{"abc", "abc"},
		{"晗戈", "晗戈"},
		{"a\xffb", "a�b"},
		{"\xe4\xb8", "�"},       // 截断的三字节序列：一个替换符（Go 逐字节会给两个）
		{"\xe4\xb8a", "�a"},     // 同上，后接 ASCII
		{"\xed\xa0\x80", "���"}, // 代理区：首字节后第二字节越界
		{"\xf0\x9f\x98", "�"},   // 截断的四字节
		{"\xc0\xaf", "��"},      // 非最短形式
		{"\xf5\x80", "��"},
	}
	for _, c := range cases {
		assertEq(t, lossyUTF8(c[0]), c[1], []byte(c[0]))
	}
}

func TestSamePathLikeRust(t *testing.T) {
	assertTrue(t, samePath("a/b", "a//b"))
	assertTrue(t, samePath("a/b/", "a/b"))
	assertTrue(t, samePath("a/./b", "a/b"))
	assertTrue(t, !samePath("./a", "a"))
	assertTrue(t, !samePath("/a", "a"))
	assertTrue(t, !samePath("a/../b", "b"))
}
