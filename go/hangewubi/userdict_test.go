// 对应 src/user_dict.rs
package hangewubi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUserDictAddAndLookup(t *testing.T) {
	d := NewUserDict()
	d.Add("test", "测试", 100)
	results := d.Lookup("test")
	assertEq(t, len(results), 1)
	assertEq(t, results[0].Text, "测试")
}

func TestUserDictNoDuplicate(t *testing.T) {
	d := NewUserDict()
	d.Add("test", "测试", 100)
	d.Add("test", "测试", 200)
	assertEq(t, d.EntryCount(), 1)
}

func TestUserDictRemove(t *testing.T) {
	d := NewUserDict()
	d.Add("test", "测试", 100)
	assertTrue(t, d.Remove("test", "测试"))
	assertEq(t, d.EntryCount(), 0)
}

func TestUserDictBoost(t *testing.T) {
	d := NewUserDict()
	d.Add("test", "测试", 100)
	d.Boost("test", "测试")
	results := d.Lookup("test")
	assertEq(t, results[0].Weight, uint32(110))
	assertEq(t, results[0].UseCount, uint32(1))
}

func TestBoostCreatesMissingEntry(t *testing.T) {
	d := NewUserDict()
	d.Boost("a", "工")
	results := d.Lookup("a")
	assertEq(t, len(results), 1)
	assertEq(t, results[0].Text, "工")
	assertEq(t, results[0].UseCount, uint32(1))
	assertEq(t, results[0].Weight, learnInitialWeight)

	// 再次 boost 同一词条应累加而非重复创建
	d.Boost("a", "工")
	results = d.Lookup("a")
	assertEq(t, len(results), 1)
	assertEq(t, results[0].UseCount, uint32(2))
	assertEq(t, results[0].Weight, learnInitialWeight+10)
}

func TestBoostWeightCapped(t *testing.T) {
	d := NewUserDict()
	d.Add("a", "工", weightCap)
	d.Boost("a", "工")
	assertEq(t, d.Lookup("a")[0].Weight, weightCap)
}

func TestUserDictSaveAndLoad(t *testing.T) {
	d := NewUserDict()
	d.Add("test", "测试", 100)
	path := filepath.Join(t.TempDir(), "user_dict.json")
	if err := d.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadUserDict(path)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, loaded.EntryCount(), 1)
	assertEq(t, loaded.Lookup("test")[0].Text, "测试")
}

func TestCustomAddRemoveList(t *testing.T) {
	d := NewUserDict()
	d.Boost("jfag", "学习")
	assertTrue(t, d.AddCustom("jfag", "晗戈", 500))
	assertTrue(t, !d.AddCustom("jfag", "晗戈", 500))
	assertTrue(t, d.AddCustom("aaaa", "甲乙", 500))
	var list [][2]string
	for _, e := range d.CustomEntries() {
		list = append(list, [2]string{e.Text, e.Code})
	}
	assertEq(t, list, [][2]string{{"甲乙", "aaaa"}, {"晗戈", "jfag"}})
	assertTrue(t, d.HasCustomPrefix("jf"))
	assertTrue(t, d.HasCustomPrefix("jfag"))
	assertTrue(t, !d.HasCustomPrefix("jfb"))
	assertEq(t, len(d.CustomLongerThan("jf")), 1)
	assertEq(t, len(d.CustomLongerThan("jfag")), 0)
	// 学习条目不能经自造词接口删除；自造词可删
	assertTrue(t, !d.RemoveCustom("jfag", "学习"))
	assertTrue(t, d.RemoveCustom("jfag", "晗戈"))
	assertTrue(t, !d.RemoveCustom("jfag", "晗戈"))
	assertTrue(t, d.Contains("jfag", "学习"))
	assertTrue(t, !d.HasCustomPrefix("jf"))
}

func TestCustomUpgradesManualEntry(t *testing.T) {
	d := NewUserDict()
	d.Add("jfag", "晗戈", 500)
	assertEq(t, len(d.CustomEntries()), 0)
	assertTrue(t, d.AddCustom("jfag", "晗戈", 500))
	assertEq(t, len(d.CustomEntries()), 1)
	assertEq(t, d.EntryCount(), 1)
}

func TestCustomJSONRoundtripAndBoostKeepsFlag(t *testing.T) {
	d := NewUserDict()
	d.AddCustom("jfag", "晗戈", 500)
	d.Boost("jfag", "晗戈")
	d.Boost("a", "工")
	path := filepath.Join(t.TempDir(), "user_dict.json")
	if err := d.Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 学习条目不写 custom 字段（与旧格式一致）
	assertEq(t, strings.Count(string(data), `"custom"`), 1)
	loaded, err := LoadUserDict(path)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, loaded.EntryCount(), 2)
	custom := loaded.CustomEntries()
	assertEq(t, len(custom), 1)
	assertEq(t, custom[0].Text, "晗戈")
	assertEq(t, custom[0].UseCount, uint32(1))
	assertTrue(t, !loaded.Lookup("a")[0].Custom)
}

func TestLoadLegacyFormat(t *testing.T) {
	legacy := `{
  "entries": {
    "a": [
      { "code": "a", "text": "工", "weight": 30, "use_count": 3 },
      { "code": "a", "text": "戈", "weight": 10, "use_count": 1 }
    ],
    "xy": [
      { "code": "xy", "text": "自造", "weight": 500, "use_count": 0 }
    ]
  }
}`
	path := filepath.Join(t.TempDir(), "user_dict.json")
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadUserDict(path)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, loaded.EntryCount(), 3)
	assertEq(t, loaded.Lookup("a")[0].Text, "工")
	assertEq(t, loaded.Lookup("a")[0].Weight, uint32(30))
	assertEq(t, loaded.Lookup("xy")[0].UseCount, uint32(0))
	assertEq(t, len(loaded.CustomEntries()), 0)
}

// ==================== Go 版新增：与 Rust serde_json 的互通 ====================

// rustFixtureDump 读取 testdata/rust_user_dict.json（由 Rust UserDict::save 写出）后的期望内容
func checkRustFixture(t *testing.T, d *UserDict) {
	t.Helper()
	type row struct {
		code, text    string
		weight, count uint32
		custom        bool
	}
	want := []row{
		{"jfag", "晗戈", 510, 1, true},
		{"a", "工", 20, 2, false},
		{"x<y", "<b>&amp;</b>", 4294967295, 0, false},
		{"q\\\"", "引\"号\\反斜杠/", 500, 0, true},
		{"zz/é", "é  😀", 10, 1, false},
		{"ctl", "\x01\b\f\t\n\r\x1f\x7f", 7, 0, true},
	}
	assertEq(t, d.EntryCount(), len(want))
	for _, w := range want {
		got := d.Lookup(w.code)
		assertEq(t, len(got), 1, w.code)
		e := got[0]
		assertEq(t, row{e.Code, e.Text, e.Weight, e.UseCount, e.Custom}, w)
	}
	var customs []string
	for _, e := range d.CustomEntries() {
		customs = append(customs, e.Code)
	}
	assertEq(t, customs, []string{"ctl", "jfag", "q\\\""})
}

func TestRustUserDictFixtureRoundtrip(t *testing.T) {
	d, err := LoadUserDict(filepath.Join("testdata", "rust_user_dict.json"))
	if err != nil {
		t.Fatal(err)
	}
	checkRustFixture(t, d)
	// Go 写回再读：内容不变；且输出为确定性的 serde 格式（编码键字节序）
	path := filepath.Join(t.TempDir(), "user_dict.json")
	if err := d.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadUserDict(path)
	if err != nil {
		t.Fatal(err)
	}
	checkRustFixture(t, back)
	golden, err := os.ReadFile(filepath.Join("testdata", "go_user_dict.json"))
	if err != nil {
		t.Fatal(err)
	}
	written, _ := os.ReadFile(path)
	assertEq(t, string(written), string(golden))
}

func TestUserDictJSONStrictness(t *testing.T) {
	bad := []string{
		`{}`,                // 缺 entries
		`{"entries": null}`, // null 不是 map
		`{"entries": {"a": null}}`,
		`{"entries": {"a": [{"code": "a", "text": "工", "weight": 1}]}}`,                 // 缺 use_count
		`{"entries": {"a": [{"Code": "a", "text": "工", "weight": 1, "use_count": 0}]}}`, // 字段名大小写敏感
		`{"entries": {"a": [{"code": "a", "text": "工", "weight": -1, "use_count": 0}]}}`,
		`{"entries": {"a": [{"code": "a", "text": "工", "weight": 4294967296, "use_count": 0}]}}`,
		`{"entries": {"a": [{"code": "a", "text": "工", "weight": 1.5, "use_count": 0}]}}`,
		`{"entries": {"a": [{"code": null, "text": "工", "weight": 1, "use_count": 0}]}}`,
		`{"entries": {"a": [{"code": "a", "text": "工", "weight": 1, "use_count": 0, "custom": null}]}}`,
		`[]`,
	}
	for _, s := range bad {
		if _, err := ParseUserDictJSON([]byte(s)); err == nil {
			t.Fatalf("应解析失败：%s", s)
		}
	}
	d, err := ParseUserDictJSON([]byte(`{"entries": {"a": [{"code": "a", "text": "工", "weight": 1, "use_count": 0, "extra": [1]}]}, "other": 1}`))
	assertTrue(t, err == nil && d.EntryCount() == 1, "未知字段应忽略", err)
	// 空词典与 serde 输出一致
	assertEq(t, string(NewUserDict().MarshalJSONPretty()), "{\n  \"entries\": {}\n}")
	// 文件不存在：空词典
	d, err = LoadUserDict(filepath.Join(t.TempDir(), "none.json"))
	assertTrue(t, err == nil && d.EntryCount() == 0)
}
