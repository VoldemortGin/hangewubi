// 对应 src/dict.rs
package hangewubi

import (
	"errors"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// DictEntry 候选词条目
type DictEntry struct {
	// Code 五笔编码
	Code string
	// Text 汉字/词组
	Text string
	// Weight 权重（越大越靠前）
	Weight uint32
	// OriginIndex 码表文件中的出现序（用于等权重时的确定性排序）
	OriginIndex int
}

// DictEngine 码表引擎：管理五笔编码到汉字的映射
type DictEngine struct {
	// 所有词条（按索引引用）
	entries []DictEntry
	// 精确匹配索引：编码 → 词条索引列表
	exactMap map[string][]int
	// 前缀匹配 Trie
	trie *Trie
	// 反查索引：词条文本 → (最短编码, 最长编码) 的词条索引（首次反查时懒构建，AddEntry 时失效）
	codeIndex map[string][2]int
	// 联想索引：首字 → 以该字开头的多字词条索引（首次联想时懒构建，AddEntry 时失效）
	phraseIndex map[rune][]int
}

// NewDictEngine 创建空码表
func NewDictEngine() *DictEngine {
	return &DictEngine{exactMap: map[string][]int{}, trie: NewTrie()}
}

// errInvalidUTF8 对应 Rust read_to_string 遇到非 UTF-8 内容时的错误
var errInvalidUTF8 = errors.New("stream did not contain valid UTF-8")

// readUTF8File 对应 Rust std::fs::read_to_string：读文件并要求内容为合法 UTF-8
func readUTF8File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errInvalidUTF8
	}
	return string(data), nil
}

// LoadFromFile 从 TSV 文件加载码表（格式：编码<TAB>汉字<TAB>权重；以 # 开头的行为注释）
func (d *DictEngine) LoadFromFile(path string) (int, error) {
	content, err := readUTF8File(path)
	if err != nil {
		return 0, err
	}
	return d.LoadFromStr(content), nil
}

// LoadFromStr 从字符串加载码表。
// 权重超过 MaxDictWeight 的行会被钳制到该上限；权重缺失或非法时取 100。
func (d *DictEngine) LoadFromStr(content string) int {
	count := 0
	for _, line := range rustLines(content) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		weight := uint32(100)
		if len(parts) > 2 {
			if w, ok := parseU32(parts[2]); ok {
				weight = w
			}
		}
		// 钳制到码表权重上限，防换码表（权重 >MaxDictWeight）静默破坏排序层级
		weight = min(weight, MaxDictWeight)
		d.AddEntry(parts[0], parts[1], weight)
		count++
	}
	return count
}

// parseU32 按 Rust u32::from_str 语义解析：可选前导 '+'，其后至少一位十进制数字，不得溢出
func parseU32(s string) (uint32, bool) {
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
		if v > 0xFFFFFFFF {
			return 0, false
		}
	}
	return uint32(v), true
}

// AddEntry 添加单个词条
func (d *DictEngine) AddEntry(code, text string, weight uint32) {
	d.codeIndex = nil
	d.phraseIndex = nil
	index := len(d.entries)
	d.trie.Insert(code, index)
	d.exactMap[code] = append(d.exactMap[code], index)
	d.entries = append(d.entries, DictEntry{Code: code, Text: text, Weight: weight, OriginIndex: index})
}

// getCodeIndex 反查索引：最短编码等长取权重高者、最长编码等长取权重高者，再取先出现者
func (d *DictEngine) getCodeIndex() map[string][2]int {
	if d.codeIndex != nil {
		return d.codeIndex
	}
	m := make(map[string][2]int)
	for i := range d.entries {
		e := &d.entries[i]
		pair, ok := m[e.Text]
		if !ok {
			m[e.Text] = [2]int{i, i}
			continue
		}
		short := &d.entries[pair[0]]
		// key = (编码长度, Reverse(权重))，严格更小才替换
		if len(e.Code) < len(short.Code) || (len(e.Code) == len(short.Code) && e.Weight > short.Weight) {
			pair[0] = i
		}
		long := &d.entries[pair[1]]
		// (编码长度, 权重) 严格更大才替换
		if len(e.Code) > len(long.Code) || (len(e.Code) == len(long.Code) && e.Weight > long.Weight) {
			pair[1] = i
		}
		m[e.Text] = pair
	}
	d.codeIndex = m
	return m
}

// ShortestCodeOf 反查：词条文本对应的最短编码（等长取权重高者，再取先出现者）
func (d *DictEngine) ShortestCodeOf(text string) (string, bool) {
	pair, ok := d.getCodeIndex()[text]
	if !ok {
		return "", false
	}
	return d.entries[pair[0]].Code, true
}

// FullCodeOf 反查：词条文本对应的全码，即码表中该文本最长的编码（等长取权重高者，再取先出现者）
func (d *DictEngine) FullCodeOf(text string) (string, bool) {
	pair, ok := d.getCodeIndex()[text]
	if !ok {
		return "", false
	}
	return d.entries[pair[1]].Code, true
}

// WordsWithPrefix 联想：文本以 prefix 开头且比它长的词条（码表出现序；同词多码会重复出现）
func (d *DictEngine) WordsWithPrefix(prefix string) []*DictEntry {
	if prefix == "" {
		return nil
	}
	first, _ := utf8.DecodeRuneInString(prefix)
	if d.phraseIndex == nil {
		m := make(map[rune][]int)
		for i := range d.entries {
			text := d.entries[i].Text
			c, size := utf8.DecodeRuneInString(text)
			if size > 0 && size < len(text) {
				m[c] = append(m[c], i)
			}
		}
		d.phraseIndex = m
	}
	var result []*DictEntry
	for _, i := range d.phraseIndex[first] {
		e := &d.entries[i]
		if len(e.Text) > len(prefix) && strings.HasPrefix(e.Text, prefix) {
			result = append(result, e)
		}
	}
	return result
}

// PhraseCode 按五笔 86 词组规则为词计算编码：
// 单字取全码；二字词各取前两码；三字词前两字各取首码、第三字取前两码；
// 四字及以上取第一、二、三字及末字的首码。
// 含非汉字、任一字码表查不到、或全码位数不足所需取码数时返回 false（不猜）。
func (d *DictEngine) PhraseCode(word string) (string, bool) {
	chars := []rune(word)
	if len(chars) == 0 || !allHan(word) {
		return "", false
	}
	// (取码的字序号, 取前几码)
	var picks [][2]int
	switch n := len(chars); n {
	case 1:
		return d.FullCodeOf(word)
	case 2:
		picks = [][2]int{{0, 2}, {1, 2}}
	case 3:
		picks = [][2]int{{0, 1}, {1, 1}, {2, 2}}
	default:
		picks = [][2]int{{0, 1}, {1, 1}, {2, 1}, {n - 1, 1}}
	}
	var code strings.Builder
	for _, p := range picks {
		full, ok := d.FullCodeOf(string(chars[p[0]]))
		if !ok {
			return "", false
		}
		take := p[1]
		// 对应 Rust full.get(..take)：越界或不在字符边界时为 None
		if take > len(full) || (take < len(full) && !utf8.RuneStart(full[take])) {
			return "", false
		}
		code.WriteString(full[:take])
	}
	return code.String(), true
}

// compareDictEntries 权重降序 → 编码长度升序 → 出现序升序。
// 同一码表内出现序唯一，故这是全序：稳定与不稳定排序结果相同。
func compareDictEntries(a, b *DictEntry) int {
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
}

// sortDictEntries 排序：权重降序 → 编码长度升序 → 出现序升序
func sortDictEntries(list []*DictEntry) {
	slices.SortFunc(list, compareDictEntries)
}

// topEntries 按 compareDictEntries 只保留最靠前的 k 个条目（大顶堆，堆顶为入选者中最靠后的），
// 等价于对全部候选排序后取前 k 个，但只需 O(n log k) 且不必先收集全部候选
type topEntries struct {
	k    int
	heap []*DictEntry
}

func newTopEntries(k int) *topEntries {
	return &topEntries{k: k, heap: make([]*DictEntry, 0, max(k, 0))}
}

// push 候选入选判定；keep 非 nil 时为过滤条件，只在候选会入选时才求值（过滤条件须无副作用）
func (t *topEntries) push(e *DictEntry, keep func(*DictEntry) bool) {
	h := t.heap
	if len(h) >= t.k && (t.k <= 0 || compareDictEntries(e, h[0]) >= 0) {
		return
	}
	if keep != nil && !keep(e) {
		return
	}
	var i int
	if len(h) < t.k {
		h = append(h, e)
		i = len(h) - 1
		for i > 0 {
			p := (i - 1) / 2
			if compareDictEntries(h[p], h[i]) >= 0 {
				break
			}
			h[p], h[i] = h[i], h[p]
			i = p
		}
	} else {
		h[0] = e
		for {
			l, worst := 2*i+1, i
			if l < len(h) && compareDictEntries(h[l], h[worst]) > 0 {
				worst = l
			}
			if r := l + 1; r < len(h) && compareDictEntries(h[r], h[worst]) > 0 {
				worst = r
			}
			if worst == i {
				break
			}
			h[i], h[worst] = h[worst], h[i]
			i = worst
		}
	}
	t.heap = h
}

// sorted 入选条目按序排列
func (t *topEntries) sorted() []*DictEntry {
	sortDictEntries(t.heap)
	return t.heap
}

func (d *DictEngine) entriesOf(indices []int) []*DictEntry {
	list := make([]*DictEntry, len(indices))
	for k, i := range indices {
		list[k] = &d.entries[i]
	}
	return list
}

// LookupExact 精确匹配查询（按权重降序）
func (d *DictEngine) LookupExact(code string) []*DictEntry {
	list := d.entriesOf(d.exactMap[code])
	sortDictEntries(list)
	return list
}

// LookupPrefix 前缀匹配查询
func (d *DictEngine) LookupPrefix(prefix string) []*DictEntry {
	list := d.entriesOf(d.trie.PrefixMatch(prefix))
	sortDictEntries(list)
	return list
}

// LookupWildcard Z 键万能键查询
func (d *DictEngine) LookupWildcard(pattern string) []*DictEntry {
	list := d.entriesOf(d.trie.WildcardMatch(pattern))
	sortDictEntries(list)
	return list
}

// Lookup 查询候选词（综合方法）：
// 含 z 且启用万能键时用通配符匹配；否则先精确匹配，再前缀匹配补充（补充只带全为汉字的条目）。
// 结果与「全量排序后截取 / 去重补充」逐项相同，只是用堆选前 maxResults 个，避免每键排序整棵子树。
func (d *DictEngine) Lookup(input string, wildcardEnabled bool, maxResults int) []*DictEntry {
	if input == "" {
		return nil
	}

	if wildcardEnabled && strings.Contains(input, "z") {
		top := newTopEntries(maxResults)
		wildcardEach(&d.trie.root, input, 0, func(i int) { top.push(&d.entries[i], nil) })
		return top.sorted()
	}

	// 精确匹配放前面
	exact := d.LookupExact(input)
	if len(exact) > 0 && len(exact) >= maxResults {
		return exact[:maxResults]
	}

	// 精确匹配（编码长度 == 输入长度，即编码等于输入）去重：同码，故按词去重、保留先出现者
	results := make([]*DictEntry, 0, max(maxResults, 0))
	for k, e := range exact {
		dup := false
		for _, prev := range exact[:k] {
			if prev.Text == e.Text {
				dup = true
				break
			}
		}
		if !dup {
			results = append(results, e)
		}
	}
	need := maxResults - len(results)
	node := d.trie.find(input)
	if need <= 0 || node == nil {
		return results
	}

	// 再加前缀匹配（编码长度 > 输入长度）：只补充全为汉字的条目，
	// 假名、希腊字母等符号条目只在输入完整编码时（精确匹配）出现
	keep := func(e *DictEntry) bool { return allHan(e.Text) }
	top := newTopEntries(need)
	eachValue(node, func(i int) {
		if e := &d.entries[i]; len(e.Code) > len(input) {
			top.push(e, keep)
		}
	})
	longer := top.sorted()
	if !hasDupCodeText(longer) {
		return append(results, longer...)
	}

	// 前 need 个里有同码同词的重复条目（码表重复行）：退回全量排序后按序去重补足
	var all []*DictEntry
	eachValue(node, func(i int) {
		if e := &d.entries[i]; len(e.Code) > len(input) && allHan(e.Text) {
			all = append(all, e)
		}
	})
	sortDictEntries(all)
	type key struct{ code, text string }
	seen := make(map[key]struct{})
	for _, e := range all {
		if len(results) >= maxResults {
			break
		}
		k := key{e.Code, e.Text}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		results = append(results, e)
	}
	return results
}

// hasDupCodeText 列表中是否有同码同词的条目
func hasDupCodeText(list []*DictEntry) bool {
	for i, a := range list {
		for _, b := range list[:i] {
			if a.Code == b.Code && a.Text == b.Text {
				return true
			}
		}
	}
	return false
}

// HasPrefix 码表中是否存在 Lookup 会匹配到的条目（同口径：含 z 通配时走等长通配，否则前缀）
func (d *DictEngine) HasPrefix(input string, wildcardEnabled bool) bool {
	if input == "" {
		return false
	}
	if wildcardEnabled && strings.Contains(input, "z") {
		return wildcardAny(&d.trie.root, input, 0)
	}
	return d.trie.HasPrefix(input)
}

// EntryCount 获取总词条数
func (d *DictEngine) EntryCount() int {
	return len(d.entries)
}
