// 对应 tests/integration_test.rs
package hangewubi

import "testing"

func loadRealDict(t *testing.T) *DictEngine {
	t.Helper()
	d := NewDictEngine()
	if _, err := d.LoadFromFile(dataPath(t, "wubi86.txt")); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLoadRealDict(t *testing.T) {
	d := loadRealDict(t)
	assertTrue(t, d.EntryCount() > 80000, "码表应有8万+词条，实际", d.EntryCount())
	t.Logf("加载了 %d 条词条", d.EntryCount())
}

func TestOneKeySimpleCodes(t *testing.T) {
	d := loadRealDict(t)
	expected := [][2]string{
		{"g", "一"}, {"f", "地"}, {"d", "在"}, {"s", "要"}, {"a", "工"}, {"h", "上"},
		{"j", "是"}, {"k", "中"}, {"l", "国"}, {"t", "和"}, {"r", "的"}, {"e", "有"},
		{"w", "人"}, {"q", "我"}, {"y", "主"}, {"u", "产"}, {"i", "不"}, {"o", "为"},
		{"p", "这"}, {"n", "民"}, {"b", "了"}, {"v", "发"}, {"c", "以"}, {"x", "经"},
	}
	for _, c := range expected {
		texts := entryTexts(d.LookupExact(c[0]))
		found := false
		for _, x := range texts {
			found = found || x == c[1]
		}
		assertTrue(t, found, "一级简码", c[0], "应包含", c[1], "实际候选:", texts)
	}
}

func TestCommonWords(t *testing.T) {
	d := loadRealDict(t)
	for _, c := range [][2]string{{"wqvb", "你好"}, {"imde", "没有"}, {"ytsm", "计算机"}} {
		texts := entryTexts(d.LookupExact(c[0]))
		found := false
		for _, x := range texts {
			found = found || x == c[1]
		}
		assertTrue(t, found, "编码", c[0], "应包含", c[1], "实际候选:", texts)
	}
}

func TestEngineWithRealDict(t *testing.T) {
	e := NewInputEngine(loadRealDict(t), NewUserDict(), DefaultConfig())
	e.HandleKey('g')
	assertTrue(t, len(e.Candidates()) > 0)
	if a := e.HandleSpace(); a.Kind == ActionCommit {
		t.Logf("g + 空格 => %s", a.Text)
	}
	e.HandleKey('r')
	if a := e.HandleSpace(); a.Kind == ActionCommit {
		t.Logf("r + 空格 => %s", a.Text)
	}
}

func TestPrefixMatchingWithRealDict(t *testing.T) {
	results := loadRealDict(t).Lookup("wq", false, 10)
	assertTrue(t, len(results) > 0, "前缀 'wq' 应有候选")
	var shown []string
	for _, e := range results {
		shown = append(shown, e.Text+"("+e.Code+")")
	}
	t.Logf("wq 的候选: %v", shown)
}

func TestFourCodeUniqueAutoCommit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AutoCommitOnUniqueFour = true
	e := NewInputEngine(loadRealDict(t), NewUserDict(), cfg)
	e.HandleKey('r')
	e.HandleKey('n')
	e.HandleKey('g')
	switch a := e.HandleKey('g'); a.Kind {
	case ActionCommit:
		t.Logf("rngg 自动上屏: %s", a.Text)
	case ActionUpdateCandidates:
		t.Log("rngg 有多个候选，未自动上屏")
	case ActionReset:
		t.Log("rngg 无匹配")
	}
}

func TestFFINonASCIIKeyIsUnhandled(t *testing.T) {
	// 非 ASCII 字节（高位置 1 / 在 i8 下为负值）应安全降级为 Unhandled，文本为空（C 侧 NULL）。
	// Rust 版此测试使用全局引擎（可能未初始化或已初始化），这里两种状态都验证
	s := NewSession()
	s.engine = NewInputEngine(dictFrom("a\t工\t9999\n"), NewUserDict(), DefaultConfig())
	for _, sess := range []*Session{NewSession(), s} {
		for _, raw := range []byte{0x80, 0xFF, 0xE4} {
			assertEq(t, sess.HandleKey(raw), Result{Action: ActionUnhandled}, "字节", raw)
			assertEq(t, sess.HandlePunctuation(raw), Result{Action: ActionUnhandled}, "字节", raw)
		}
	}
}
