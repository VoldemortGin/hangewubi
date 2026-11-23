// 对应 src/user_dict.rs
package hangewubi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// UserEntry 用户词条
type UserEntry struct {
	Code   string
	Text   string
	Weight uint32
	// UseCount 使用次数
	UseCount uint32
	// Custom 是否为用户自造词条（码表外的词，经造词编码入库）；false 为词频学习/手工条目。
	// 旧版 user_dict.json 无此字段，按 false 加载；为 false 时不写出，保持旧格式不变。
	Custom bool
}

// UserDict 用户词典（JSON 结构：{"entries": {编码: [词条...]}}）
type UserDict struct {
	entries map[string][]UserEntry
}

const (
	// learnInitialWeight 自学习创建的新词条初始权重
	learnInitialWeight uint32 = 10
	// weightCap 权重上限，防止长期使用后无限膨胀
	weightCap uint32 = 100_000
)

// NewUserDict 创建空用户词典
func NewUserDict() *UserDict {
	return &UserDict{entries: map[string][]UserEntry{}}
}

// LoadUserDict 从文件加载用户词典；文件不存在（含无法 stat）时返回空词典
func LoadUserDict(path string) (*UserDict, error) {
	if _, err := os.Stat(path); err != nil {
		return NewUserDict(), nil
	}
	content, err := readUTF8File(path)
	if err != nil {
		return nil, err
	}
	return ParseUserDictJSON([]byte(content))
}

// Save 保存用户词典到文件（serde_json::to_string_pretty 同款格式，编码键按字节序排序）
func (u *UserDict) Save(path string) error {
	return os.WriteFile(path, u.MarshalJSONPretty(), 0o666)
}

// Clone 深拷贝（对应 Rust #[derive(Clone)]）
func (u *UserDict) Clone() *UserDict {
	c := NewUserDict()
	for k, v := range u.entries {
		c.entries[k] = append([]UserEntry(nil), v...)
	}
	return c
}

// sortedCodes 编码键按字节序排列（Rust 用 HashMap 迭代，序不定；Go 侧取确定性顺序）
func (u *UserDict) sortedCodes() []string {
	codes := make([]string, 0, len(u.entries))
	for k := range u.entries {
		codes = append(codes, k)
	}
	sort.Strings(codes)
	return codes
}

// Add 添加用户词条（同码同词已存在则忽略）
func (u *UserDict) Add(code, text string, weight uint32) {
	list := u.entries[code]
	for _, e := range list {
		if e.Text == text {
			u.entries[code] = list
			return
		}
	}
	u.entries[code] = append(list, UserEntry{Code: code, Text: text, Weight: weight})
}

// AddCustom 添加自造词条：已有同码同词的自造词返回 false；
// 已有同码同词的非自造条目（如手工添加）则升级为自造词并返回 true。
func (u *UserDict) AddCustom(code, text string, weight uint32) bool {
	list := u.entries[code]
	for i := range list {
		if list[i].Text == text {
			u.entries[code] = list
			if list[i].Custom {
				return false
			}
			list[i].Custom = true
			return true
		}
	}
	u.entries[code] = append(list, UserEntry{Code: code, Text: text, Weight: weight, Custom: true})
	return true
}

// RemoveCustom 删除一条自造词（非自造的词频学习条目不受影响）
func (u *UserDict) RemoveCustom(code, text string) bool {
	isCustom := false
	for _, e := range u.entries[code] {
		if e.Text == text && e.Custom {
			isCustom = true
			break
		}
	}
	return isCustom && u.Remove(code, text)
}

// Contains 是否已有同码同词的条目（自造或学习）
func (u *UserDict) Contains(code, text string) bool {
	for _, e := range u.entries[code] {
		if e.Text == text {
			return true
		}
	}
	return false
}

func sortByCodeText(list []*UserEntry) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Code != list[j].Code {
			return list[i].Code < list[j].Code
		}
		return list[i].Text < list[j].Text
	})
}

// CustomEntries 全部自造词，按编码再按词排序（确定性顺序）
func (u *UserDict) CustomEntries() []*UserEntry {
	var list []*UserEntry
	for _, code := range u.sortedCodes() {
		v := u.entries[code]
		for i := range v {
			if v[i].Custom {
				list = append(list, &v[i])
			}
		}
	}
	sortByCodeText(list)
	return list
}

// indexedEntry 词条及其在所属编码列表中的下标：按 (编码, 下标) 比较即复现「编码字节序遍历、
// 同码按列表顺序」的收集顺序，用作稳定排序的最终决胜键，从而不必每次先排序全部编码键
type indexedEntry struct {
	e *UserEntry
	i int
}

// sortIndexed 按 primary 排序，primary 相等时按 (编码, 下标) 决胜（与先按编码键序收集再稳定排序等价），
// 返回词条列表
func sortIndexed(list []indexedEntry, primary func(a, b *UserEntry) int) []*UserEntry {
	slices.SortFunc(list, func(a, b indexedEntry) int {
		if c := primary(a.e, b.e); c != 0 {
			return c
		}
		if c := strings.Compare(a.e.Code, b.e.Code); c != 0 {
			return c
		}
		return a.i - b.i
	})
	if len(list) == 0 {
		return nil
	}
	out := make([]*UserEntry, len(list))
	for k, x := range list {
		out[k] = x.e
	}
	return out
}

// CustomLongerThan 编码以 prefix 开头且更长的自造词（前缀匹配补充），权重降序 → 编码 → 词
func (u *UserDict) CustomLongerThan(prefix string) []*UserEntry {
	var list []indexedEntry
	for code, v := range u.entries {
		if len(code) <= len(prefix) || !strings.HasPrefix(code, prefix) {
			continue
		}
		for i := range v {
			if v[i].Custom {
				list = append(list, indexedEntry{&v[i], i})
			}
		}
	}
	return sortIndexed(list, func(a, b *UserEntry) int {
		if a.Weight != b.Weight {
			if a.Weight > b.Weight {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
}

// CustomWithTextPrefix 联想：文本以 prefix 开头且比它长的自造词（每次实时扫描，增删即时生效）
func (u *UserDict) CustomWithTextPrefix(prefix string) []*UserEntry {
	var list []indexedEntry
	for _, v := range u.entries {
		for i := range v {
			e := &v[i]
			if e.Custom && len(e.Text) > len(prefix) && strings.HasPrefix(e.Text, prefix) {
				list = append(list, indexedEntry{e, i})
			}
		}
	}
	return sortIndexed(list, func(a, b *UserEntry) int {
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
}

// HasCustomPrefix 是否存在编码以 prefix 开头（含相等）的自造词
func (u *UserDict) HasCustomPrefix(prefix string) bool {
	for code, v := range u.entries {
		if !strings.HasPrefix(code, prefix) {
			continue
		}
		for _, e := range v {
			if e.Custom {
				return true
			}
		}
	}
	return false
}

// Remove 删除用户词条
func (u *UserDict) Remove(code, text string) bool {
	list, ok := u.entries[code]
	if !ok {
		return false
	}
	kept := list[:0]
	for _, e := range list {
		if e.Text != text {
			kept = append(kept, e)
		}
	}
	removed := len(kept) < len(list)
	u.entries[code] = kept
	if removed && len(kept) == 0 {
		delete(u.entries, code)
	}
	return removed
}

func saturatingAddU32(a, b uint32) uint32 {
	if a > 0xFFFFFFFF-b {
		return 0xFFFFFFFF
	}
	return a + b
}

// Boost 提升词频（每次选中时调用）。
// insert-or-increment 语义：条目已存在则累加词频，不存在则以初始权重创建。
func (u *UserDict) Boost(code, text string) {
	list := u.entries[code]
	for i := range list {
		if list[i].Text == text {
			list[i].UseCount = saturatingAddU32(list[i].UseCount, 1)
			list[i].Weight = min(saturatingAddU32(list[i].Weight, 10), weightCap)
			u.entries[code] = list
			return
		}
	}
	u.entries[code] = append(list, UserEntry{Code: code, Text: text, Weight: learnInitialWeight, UseCount: 1})
}

// Lookup 查询用户词条：权重降序；等权重时按 text 升序，保证跨重启的确定性顺序
func (u *UserDict) Lookup(code string) []*UserEntry {
	v := u.entries[code]
	list := make([]*UserEntry, len(v))
	for i := range v {
		list[i] = &v[i]
	}
	slices.SortStableFunc(list, func(a, b *UserEntry) int {
		if a.Weight != b.Weight {
			if a.Weight > b.Weight {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Text, b.Text)
	})
	return list
}

// EntryCount 总词条数
func (u *UserDict) EntryCount() int {
	n := 0
	for _, v := range u.entries {
		n += len(v)
	}
	return n
}

// ==================== JSON 读写（与 serde_json 互通）====================

// MarshalJSONPretty 按 serde_json::to_string_pretty 的格式序列化（两空格缩进、`": "` 分隔、
// 末尾无换行、字符串转义规则同 serde_json）。编码键按字节序排序，同一内容输出确定。
func (u *UserDict) MarshalJSONPretty() []byte {
	var b bytes.Buffer
	if len(u.entries) == 0 {
		b.WriteString("{\n  \"entries\": {}\n}")
		return b.Bytes()
	}
	b.WriteString("{\n  \"entries\": {\n")
	for ci, code := range u.sortedCodes() {
		if ci > 0 {
			b.WriteString(",\n")
		}
		b.WriteString("    ")
		writeJSONString(&b, code)
		list := u.entries[code]
		if len(list) == 0 {
			b.WriteString(": []")
			continue
		}
		b.WriteString(": [\n")
		for i, e := range list {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString("      {\n        \"code\": ")
			writeJSONString(&b, e.Code)
			b.WriteString(",\n        \"text\": ")
			writeJSONString(&b, e.Text)
			b.WriteString(",\n        \"weight\": ")
			b.WriteString(strconv.FormatUint(uint64(e.Weight), 10))
			b.WriteString(",\n        \"use_count\": ")
			b.WriteString(strconv.FormatUint(uint64(e.UseCount), 10))
			if e.Custom {
				b.WriteString(",\n        \"custom\": true")
			}
			b.WriteString("\n      }")
		}
		b.WriteString("\n    ]")
	}
	b.WriteString("\n  }\n}")
	return b.Bytes()
}

// writeJSONString 按 serde_json 规则写 JSON 字符串：只转义 `"` `\` 与 U+0000–U+001F
// （\b \f \n \r \t 用短形式，其余为小写 \u00xx）；非 ASCII、`/`、`<>&`、U+2028/2029、DEL 原样输出
func writeJSONString(b *bytes.Buffer, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&0xF])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
}

// ParseUserDictJSON 解析 user_dict.json，缺省/类型规则对齐 serde 派生：
// 顶层必须有 "entries"（对象，不可为 null）；词条的 code/text/weight/use_count 必填且类型正确，
// custom 可缺省（缺省为 false）；未知字段忽略；字段名大小写敏感。
func ParseUserDictJSON(data []byte) (*UserDict, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	if top == nil {
		return nil, errors.New("invalid type: null, expected struct UserDict")
	}
	rawEntries, ok := top["entries"]
	if !ok {
		return nil, errors.New("missing field `entries`")
	}
	if isJSONNull(rawEntries) {
		return nil, errors.New("invalid type: null, expected a map")
	}
	var codes map[string]json.RawMessage
	if err := json.Unmarshal(rawEntries, &codes); err != nil {
		return nil, err
	}
	dict := NewUserDict()
	for code, rawList := range codes {
		if isJSONNull(rawList) {
			return nil, errors.New("invalid type: null, expected a sequence")
		}
		var items []json.RawMessage
		if err := json.Unmarshal(rawList, &items); err != nil {
			return nil, err
		}
		list := make([]UserEntry, 0, len(items))
		for _, raw := range items {
			e, err := parseUserEntry(raw)
			if err != nil {
				return nil, err
			}
			list = append(list, e)
		}
		dict.entries[code] = list
	}
	return dict, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func parseUserEntry(raw json.RawMessage) (UserEntry, error) {
	var e UserEntry
	if isJSONNull(raw) {
		return e, errors.New("invalid type: null, expected struct UserEntry")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return e, err
	}
	field := func(name string, dst any) error {
		v, ok := fields[name]
		if !ok {
			return fmt.Errorf("missing field `%s`", name)
		}
		if isJSONNull(v) {
			return fmt.Errorf("invalid type: null for field `%s`", name)
		}
		return json.Unmarshal(v, dst)
	}
	if err := field("code", &e.Code); err != nil {
		return e, err
	}
	if err := field("text", &e.Text); err != nil {
		return e, err
	}
	if err := field("weight", &e.Weight); err != nil {
		return e, err
	}
	if err := field("use_count", &e.UseCount); err != nil {
		return e, err
	}
	if _, ok := fields["custom"]; ok {
		if err := field("custom", &e.Custom); err != nil {
			return e, err
		}
	}
	return e, nil
}
