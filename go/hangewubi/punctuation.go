// 对应 src/punctuation.rs
package hangewubi

import "strings"

// PunctuationConverter 标点转换器：英文标点 → 中文标点
type PunctuationConverter struct {
	// 简单映射（一对一）
	simpleMap map[rune]rune
	// 成对标点状态（true=下一个输出左标点；缺省视为 true）
	pairState map[rune]bool
	// 成对标点映射：英文标点 → (左中文标点, 右中文标点)
	pairMap map[rune][2]rune
	// Enabled 是否启用中文标点
	Enabled bool
}

// NewPunctuationConverter 创建默认（启用中文标点）的转换器
func NewPunctuationConverter() *PunctuationConverter {
	return &PunctuationConverter{
		simpleMap: map[rune]rune{
			',':  '，',
			'.':  '。',
			'?':  '？',
			'!':  '！',
			':':  '：',
			';':  '；',
			'\\': '、',
			'~':  '～',
			'@':  '@',
			'#':  '#',
			'%':  '%',
			'&':  '&',
			'*':  '*',
			'-':  '－',
			'_':  '—',
			'+':  '+',
			'=':  '=',
			'$':  '￥',
		},
		pairState: map[rune]bool{},
		pairMap: map[rune][2]rune{
			'"':  {'“', '”'},
			'\'': {'‘', '’'},
			'(':  {'（', '）'},
			'[':  {'【', '】'},
			'{':  {'｛', '｝'},
			'<':  {'《', '》'},
		},
		Enabled: true,
	}
}

// Convert 转换标点符号；返回 (中文标点, true)，非标点字符或未启用时返回 ("", false)
func (p *PunctuationConverter) Convert(ch rune) (string, bool) {
	if !p.Enabled {
		return "", false
	}

	// 成对标点处理
	if pair, ok := p.pairMap[ch]; ok {
		isLeft, seen := p.pairState[ch]
		if !seen {
			isLeft = true
		}
		result := pair[1]
		if isLeft {
			result = pair[0]
		}
		p.pairState[ch] = !isLeft
		return string(result), true
	}

	// 右括号直接映射
	switch ch {
	case ')':
		return "）", true
	case ']':
		return "】", true
	case '}':
		return "｝", true
	case '>':
		return "》", true
	}

	// 六点省略号（两个省略号字符）
	if ch == '^' {
		return "……", true
	}

	// 简单映射
	if cn, ok := p.simpleMap[ch]; ok {
		return string(cn), true
	}
	return "", false
}

// IsPunctuation 判断字符是否为可转换的标点
func IsPunctuation(ch rune) bool {
	return strings.ContainsRune(",.?!:;\\~@#%&*-_+=$^\"'()[]{}<>", ch)
}

// ResetPairs 重置成对标点状态
func (p *PunctuationConverter) ResetPairs() {
	clear(p.pairState)
}

// ToFullWidth 半角 ASCII 可打印字符转全角：U+0021–U+007E → U+FF01–U+FF5E，空格 → U+3000；其余原样
func ToFullWidth(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == ' ':
			b.WriteRune('　')
		case c >= '!' && c <= '~':
			b.WriteRune(c + 0xFEE0)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
