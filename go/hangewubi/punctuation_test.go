// 对应 src/punctuation.rs
package hangewubi

import "testing"

func convertOK(t *testing.T, p *PunctuationConverter, ch rune, want string) {
	t.Helper()
	got, ok := p.Convert(ch)
	if !ok || got != want {
		t.Fatalf("Convert(%q) = (%q, %v), want (%q, true)", ch, got, ok, want)
	}
}

func convertNone(t *testing.T, p *PunctuationConverter, ch rune) {
	t.Helper()
	if got, ok := p.Convert(ch); ok {
		t.Fatalf("Convert(%q) = %q, want None", ch, got)
	}
}

func TestToFullWidth(t *testing.T) {
	assertEq(t, ToFullWidth("aZ09 !~"), "ａＺ０９　！～")
	assertEq(t, ToFullWidth("，。五"), "，。五")
}

func TestSimplePunctuation(t *testing.T) {
	p := NewPunctuationConverter()
	convertOK(t, p, ',', "，")
	convertOK(t, p, '.', "。")
	convertOK(t, p, '?', "？")
	convertOK(t, p, '!', "！")
	convertOK(t, p, ':', "：")
	convertOK(t, p, '$', "￥")
}

func TestHalfWidthSymbols(t *testing.T) {
	p := NewPunctuationConverter()
	for _, ch := range []rune{'@', '#', '%', '&', '+', '=', '*'} {
		convertOK(t, p, ch, string(ch))
	}
}

func TestCaretSixDotsEllipsis(t *testing.T) {
	convertOK(t, NewPunctuationConverter(), '^', "……")
}

func TestPairedPunctuation(t *testing.T) {
	p := NewPunctuationConverter()
	// 引号交替输出
	convertOK(t, p, '"', "“")
	convertOK(t, p, '"', "”")
	convertOK(t, p, '"', "“")
}

func TestBrackets(t *testing.T) {
	p := NewPunctuationConverter()
	convertOK(t, p, '(', "（")
	convertOK(t, p, ')', "）")
	convertOK(t, p, '[', "【")
	convertOK(t, p, ']', "】")
	convertOK(t, p, '<', "《")
	convertOK(t, p, '>', "》")
}

func TestPunctuationDisabled(t *testing.T) {
	p := NewPunctuationConverter()
	p.Enabled = false
	convertNone(t, p, ',')
}

func TestNonPunctuation(t *testing.T) {
	p := NewPunctuationConverter()
	convertNone(t, p, 'a')
	convertNone(t, p, '1')
}

func TestIsPunctuation(t *testing.T) {
	assertTrue(t, IsPunctuation(','))
	assertTrue(t, IsPunctuation('"'))
	assertTrue(t, !IsPunctuation('a'))
	assertTrue(t, !IsPunctuation('1'))
}

func TestResetPairs(t *testing.T) {
	p := NewPunctuationConverter()
	p.Convert('"') // 输出左引号
	p.ResetPairs()
	// 重置后应该重新从左引号开始
	convertOK(t, p, '"', "“")
}
