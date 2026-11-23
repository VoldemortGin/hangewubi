// 对应 src/dict.rs
package hangewubi

import "testing"

func sampleDict() *DictEngine {
	d := NewDictEngine()
	d.LoadFromStr(`# 测试码表
a	工	9999
aa	式	5000
aad	芝	2000
aadk	芽	1500
aadn	萌	1200
ab	节	4000
abc	苛	1000
b	了	9998
bb	子	5500
`)
	return d
}

func entryTexts(list []*DictEntry) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, e.Text)
	}
	return out
}

func codeOf(t *testing.T, f func(string) (string, bool), text string) *string {
	t.Helper()
	if c, ok := f(text); ok {
		return &c
	}
	return nil
}

func assertOpt(t *testing.T, got *string, want string, ok bool) {
	t.Helper()
	if !ok {
		if got != nil {
			t.Fatalf("got %q, want None", *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Fatalf("got %v, want Some(%q)", got, want)
	}
}

func TestLoadDict(t *testing.T) {
	assertEq(t, sampleDict().EntryCount(), 9)
}

func TestDictExactMatch(t *testing.T) {
	results := sampleDict().LookupExact("a")
	assertEq(t, len(results), 1)
	assertEq(t, results[0].Text, "工")
}

func TestDictPrefixMatch(t *testing.T) {
	results := sampleDict().LookupPrefix("aa")
	assertEq(t, len(results), 4) // aa, aad, aadk, aadn
	assertEq(t, results[0].Text, "式")
}

func TestLookupComprehensive(t *testing.T) {
	results := sampleDict().Lookup("a", false, 5)
	assertEq(t, results[0].Text, "工")
	assertTrue(t, len(results) <= 5)
}

func TestWildcardLookup(t *testing.T) {
	texts := entryTexts(sampleDict().Lookup("az", true, 10))
	has := func(s string) bool {
		for _, x := range texts {
			if x == s {
				return true
			}
		}
		return false
	}
	assertTrue(t, has("式"))
	assertTrue(t, has("节"))
}

func TestShortestCodeOf(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("vbg\t好\t10\nvb\t好\t10\nvbf\t妇\t5\n")
	assertOpt(t, codeOf(t, d.ShortestCodeOf, "好"), "vb", true)
	assertOpt(t, codeOf(t, d.ShortestCodeOf, "妇"), "vbf", true)
	assertOpt(t, codeOf(t, d.ShortestCodeOf, "无"), "", false)
	d.AddEntry("v", "好", 1)
	assertOpt(t, codeOf(t, d.ShortestCodeOf, "好"), "v", true)
}

func phraseDict() *DictEngine {
	d := NewDictEngine()
	// 晗=jfwk 戈=agnt 五=gghg 笔=ttfn 输=lwgj 入=ty（只有二码：取首码够、取二码够）
	// 一=g / ggll（一级简码 + 全码）
	d.LoadFromStr("j\t晗\t1\njfwk\t晗\t1\na\t戈\t10\nagnt\t戈\t10\ngg\t五\t1\ngghg\t五\t1\n" +
		"t\t笔\t1\nttfn\t笔\t1\nlwgj\t输\t1\nty\t入\t1\ng\t一\t20\nggll\t一\t10\n" +
		"k\t口\t1\n")
	return d
}

func TestFullCodeOfTakesLongest(t *testing.T) {
	d := phraseDict()
	assertOpt(t, codeOf(t, d.FullCodeOf, "一"), "ggll", true)
	assertOpt(t, codeOf(t, d.ShortestCodeOf, "一"), "g", true)
	assertOpt(t, codeOf(t, d.FullCodeOf, "入"), "ty", true)
	assertOpt(t, codeOf(t, d.FullCodeOf, "无"), "", false)
}

func TestPhraseCodeRules(t *testing.T) {
	d := phraseDict()
	pc := func(w string) *string { return codeOf(t, d.PhraseCode, w) }
	// 单字：全码
	assertOpt(t, pc("晗"), "jfwk", true)
	// 二字：各取前两码
	assertOpt(t, pc("晗戈"), "jfag", true)
	assertOpt(t, pc("一入"), "ggty", true)
	// 三字：首码 + 首码 + 前两码
	assertOpt(t, pc("晗戈五"), "jagg", true)
	// 四字：各取首码
	assertOpt(t, pc("晗戈五笔"), "jagt", true)
	// 五字及以上：一、二、三、末字首码
	assertOpt(t, pc("晗戈五笔输入"), "jagt", true)
	assertOpt(t, pc("晗戈五一笔输"), "jagl", true)
}

func TestPhraseCodeFailures(t *testing.T) {
	d := phraseDict()
	pc := func(w string) *string { return codeOf(t, d.PhraseCode, w) }
	// 查不到的字
	assertOpt(t, pc("晗龘"), "", false)
	assertOpt(t, pc("龘"), "", false)
	// 含非汉字
	assertOpt(t, pc("晗a"), "", false)
	assertOpt(t, pc("晗，戈"), "", false)
	assertOpt(t, pc(""), "", false)
	// 全码位数不足所需取码数（口 只有一码，二字词需取两码）
	assertOpt(t, pc("口晗"), "", false)
	// 只需首码时不受影响
	assertOpt(t, pc("口晗戈五"), "kjag", true)
}

func TestPhraseCodeMatchesRealDict(t *testing.T) {
	d := NewDictEngine()
	if _, err := d.LoadFromFile(dataPath(t, "wubi86.txt")); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"中国", "khlg"}, {"输入法", "ltif"}, {"中华人民共和国", "kwwl"}} {
		assertOpt(t, codeOf(t, d.PhraseCode, c[0]), c[1], true)
	}
	assertOpt(t, codeOf(t, d.PhraseCode, "晗戈"), "jwag", true)
}

func TestWordsWithPrefixAndInvalidation(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("a\t中\t9\naa\t中国\t8\nkhlg\t中国\t7\nb\t国中\t6\nc\t中国人\t5\n")
	texts := func(p string) []string { return entryTexts(d.WordsWithPrefix(p)) }
	assertEq(t, texts("中"), []string{"中国", "中国", "中国人"})
	assertEq(t, texts("中国"), []string{"中国人"})
	assertEq(t, len(texts("中国人")), 0)
	assertEq(t, len(texts("")), 0)
	// 新增词条后索引失效重建
	d.AddEntry("d", "中间", 1)
	assertEq(t, texts("中"), []string{"中国", "中国", "中国人", "中间"})
}

func TestPrefixSupplementOnlyHan(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("c\t又\t100\ncojp\tァ\t890\ncojp\tア\t880\ncopj\t①\t870\ncbcd\t骚\t500\ncojp\t𰀀\t10\n")
	texts := func(code string) []string { return entryTexts(d.Lookup(code, false, 10)) }
	// 前缀补充只带出全为汉字的条目（含扩展区汉字）
	assertEq(t, texts("c"), []string{"又", "骚", "𰀀"})
	assertEq(t, texts("coj"), []string{"𰀀"})
	// 完整编码（精确匹配）仍能打出符号
	assertEq(t, texts("cojp"), []string{"ァ", "ア", "𰀀"})
	assertEq(t, texts("copj"), []string{"①"})
	// 前缀存在性不受过滤影响
	assertTrue(t, d.HasPrefix("co", false))
	assertTrue(t, d.HasPrefix("cop", false))
}

func TestDictHasPrefix(t *testing.T) {
	d := sampleDict()
	assertTrue(t, d.HasPrefix("aad", false))
	assertTrue(t, d.HasPrefix("a", false))
	assertTrue(t, !d.HasPrefix("aac", false))
	assertTrue(t, !d.HasPrefix("", false))
	assertTrue(t, d.HasPrefix("az", true))
	assertTrue(t, !d.HasPrefix("az", false))
}

func TestEmptyInput(t *testing.T) {
	assertEq(t, len(sampleDict().Lookup("", false, 5)), 0)
}

func TestNoMatch(t *testing.T) {
	assertEq(t, len(sampleDict().LookupExact("xyz")), 0)
}

func TestWeightClampedToMax(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("a\t工\t99999\n")
	entries := d.LookupExact("a")
	assertEq(t, len(entries), 1)
	assertEq(t, entries[0].Weight, MaxDictWeight)
}

func TestWeightBelowMaxUntouched(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("a\t工\t500\n")
	assertEq(t, d.LookupExact("a")[0].Weight, uint32(500))
}

func TestDeterministicEqualWeightOrdering(t *testing.T) {
	content := "ab\t波\t100\nac\t茨\t100\nad\t德\t100\nae\t鹅\t100\naf\t佛\t100\n"
	order := func() []string {
		d := NewDictEngine()
		d.LoadFromStr(content)
		return entryTexts(d.Lookup("a", false, 10))
	}
	first := order()
	assertEq(t, first, []string{"波", "茨", "德", "鹅", "佛"})
	for i := 0; i < 50; i++ {
		assertEq(t, order(), first)
	}
}

// Go 版新增：权重解析对齐 Rust u32::from_str（接受前导 '+'，非法 / 溢出取 100）
func TestWeightParseLikeRust(t *testing.T) {
	d := NewDictEngine()
	d.LoadFromStr("a\t甲\t+7\nb\t乙\t-1\nc\t丙\t4294967296\nd\t丁\nE\t戊\t 3\n")
	assertEq(t, d.LookupExact("a")[0].Weight, uint32(7))
	assertEq(t, d.LookupExact("b")[0].Weight, uint32(100))
	assertEq(t, d.LookupExact("c")[0].Weight, uint32(100))
	assertEq(t, d.LookupExact("d")[0].Weight, uint32(100))
	assertEq(t, d.LookupExact("E")[0].Weight, uint32(100))
}
