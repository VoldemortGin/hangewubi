// 对应 src/charset.rs
package hangewubi

import (
	_ "embed"
	"sort"
	"strings"
	"sync"
)

// stCharacters OpenCC 简→繁单字表（Apache-2.0），为 data/STCharacters.txt 的逐字节副本（测试防漂移）
//
//go:embed STCharacters.txt
var stCharacters string

// gb2312Hanzi GB2312 一二级汉字（6763 字，按码点升序，换行分隔），由 scripts/gen_gb2312_table.py 生成
//
//go:embed gb2312_hanzi.txt
var gb2312Hanzi string

var (
	stMapOnce sync.Once
	stMapData map[rune]rune

	gb2312Once sync.Once
	gb2312Data []rune
)

func stMap() map[rune]rune {
	stMapOnce.Do(func() {
		m := make(map[rune]rune)
		for _, line := range rustLines(stCharacters) {
			if strings.HasPrefix(line, "#") {
				continue
			}
			simp, trad, ok := strings.Cut(line, "\t")
			if !ok {
				continue
			}
			sr := []rune(simp)
			first, _, _ := strings.Cut(trad, " ")
			tr := []rune(first)
			if len(sr) != 1 || len(tr) == 0 {
				continue
			}
			m[sr[0]] = tr[0]
		}
		stMapData = m
	})
	return stMapData
}

// ToTraditional 简→繁单字转换：按字映射取第一个繁体候选，未收录字原样保留
func ToTraditional(s string) string {
	m := stMap()
	var b strings.Builder
	for _, c := range s {
		if t, ok := m[c]; ok {
			c = t
		}
		b.WriteRune(c)
	}
	return b.String()
}

// isHan 是否为汉字（CJK 统一表意文字及其扩展 / 兼容区），区间与 Rust 版逐一相同
func isHan(c rune) bool {
	return (c >= 0x3400 && c <= 0x4DBF) ||
		(c >= 0x4E00 && c <= 0x9FFF) ||
		(c >= 0xF900 && c <= 0xFAFF) ||
		(c >= 0x20000 && c <= 0x2FA1F) ||
		(c >= 0x30000 && c <= 0x323AF)
}

// allHan 文本中每个字符都是汉字（空串为 true，与 Rust Iterator::all 一致）
func allHan(s string) bool {
	for _, c := range s {
		if !isHan(c) {
			return false
		}
	}
	return true
}

func gb2312Table() []rune {
	gb2312Once.Do(func() {
		table := make([]rune, 0, 6763)
		for _, c := range gb2312Hanzi {
			if c != '\n' && c != '\r' {
				table = append(table, c)
			}
		}
		gb2312Data = table
	})
	return gb2312Data
}

// inGB2312 单个汉字是否在 GB2312 一二级汉字内
func inGB2312(c rune) bool {
	table := gb2312Table()
	i := sort.Search(len(table), func(i int) bool { return table[i] >= c })
	return i < len(table) && table[i] == c
}

// IsGB2312Text 文本中每个汉字都在 GB2312 内（非汉字字符不参与判断）
func IsGB2312Text(s string) bool {
	for _, c := range s {
		if isHan(c) && !inGB2312(c) {
			return false
		}
	}
	return true
}

// rustLines 按 Rust str::lines 语义切行：以 \n 分隔，以 \n 结尾的行再去掉一个行尾 \r
// （末行无 \n 时保留其 \r），末尾空行不产出
func rustLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	last := len(lines) - 1
	if lines[last] == "" {
		lines = lines[:last]
	}
	for i := range lines {
		if i < last {
			lines[i] = strings.TrimSuffix(lines[i], "\r")
		}
	}
	return lines
}
