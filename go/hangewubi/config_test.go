// 对应 src/config.rs
package hangewubi

import (
	"path/filepath"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	c := DefaultConfig()
	assertEq(t, c.CandidateCount, 5)
	assertTrue(t, c.AutoCommitOnUniqueFour)
	assertTrue(t, c.WildcardZEnabled)
	assertTrue(t, c.PhraseFirst)
}

func TestConfigRoundtrip(t *testing.T) {
	c := DefaultConfig()
	d, err := parseConfigTOML(c.TOML())
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, d.CandidateCount, c.CandidateCount)
	assertEq(t, d.AutoCommitOnUniqueFour, c.AutoCommitOnUniqueFour)
}

// 以下为 Go 版新增：TOML 输出与 Rust toml::to_string_pretty 一致、能读仓库的 data/config.toml

func TestConfigTOMLMatchesRust(t *testing.T) {
	want := "candidate_count = 5\nauto_commit_on_unique_four = true\nwildcard_z_enabled = true\n" +
		"phrase_first = true\nauto_commit_first_five = true\nenter_key_action = 0\nempty_code_action = 0\n" +
		"pinyin_mixed_enabled = false\ncode_hint = true\ncommon_chars_only = false\nauto_phrase = false\nassociation = false\n"
	c := DefaultConfig()
	assertEq(t, c.TOML(), want)

	c.DictPath = ptr("data/wubi86.txt")
	c.UserDictPath = ptr(`a "b"\c`)
	got := c.TOML()
	wantPaths := "candidate_count = 5\nauto_commit_on_unique_four = true\nwildcard_z_enabled = true\n" +
		"phrase_first = true\nauto_commit_first_five = true\nenter_key_action = 0\nempty_code_action = 0\n" +
		"dict_path = \"data/wubi86.txt\"\nuser_dict_path = 'a \"b\"\\c'\n" +
		"pinyin_mixed_enabled = false\ncode_hint = true\ncommon_chars_only = false\nauto_phrase = false\nassociation = false\n"
	assertEq(t, got, wantPaths)
	back, err := parseConfigTOML(got)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, *back.DictPath, "data/wubi86.txt")
	assertEq(t, *back.UserDictPath, `a "b"\c`)

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, loaded, back)
}

func TestLoadRepoConfig(t *testing.T) {
	c, err := LoadConfig(dataPath(t, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, *c.DictPath, "data/wubi86.txt")
	assertEq(t, *c.UserDictPath, "data/user_dict.json")
	assertTrue(t, c.CodeHint && c.AutoCommitFirstFive && c.PinyinDictPath == nil)

	_, err = parseConfigTOML("candidate_count = true\n")
	assertTrue(t, err != nil, "类型不符应报错")
	_, err = parseConfigTOML("enter_key_action = 256\n")
	assertTrue(t, err != nil, "u8 越界应报错")
	c, err = parseConfigTOML("unknown_key = 1 # 注释\nassociation = true\n")
	assertTrue(t, err == nil && c.Association, "未知键忽略")
}
