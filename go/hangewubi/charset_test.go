// 对应 src/charset.rs
package hangewubi

import (
	"bytes"
	"os"
	"testing"
)

func TestGB2312TotalIs6763(t *testing.T) {
	n := 0
	for c := rune(0x4E00); c <= 0x9FFF; c++ {
		if inGB2312(c) {
			n++
		}
	}
	assertEq(t, n, 6763)
}

func TestGB2312Text(t *testing.T) {
	assertTrue(t, IsGB2312Text("汉字"))
	assertTrue(t, IsGB2312Text("A1，。"))
	assertTrue(t, !IsGB2312Text("龘"))
	assertTrue(t, !IsGB2312Text("工龘"))
}

func TestToTraditional(t *testing.T) {
	assertEq(t, ToTraditional("汉语 ABC，国"), "漢語 ABC，國")
	assertEq(t, ToTraditional("𠀀工"), "𠀀工")
}

func TestSTTableSize(t *testing.T) {
	assertTrue(t, len(stMap()) > 3000)
}

// 以下为 Go 版新增：嵌入数据的防漂移与格式校验

func TestGB2312TableWellFormed(t *testing.T) {
	table := gb2312Table()
	assertEq(t, len(table), 6763)
	for i, c := range table {
		assertTrue(t, isHan(c), "非汉字", string(c))
		if i > 0 && table[i-1] >= c {
			t.Fatalf("第 %d 字 %q 未严格升序（前一字 %q）", i, c, table[i-1])
		}
	}
	// 文件只含汉字与换行
	for _, c := range gb2312Hanzi {
		assertTrue(t, c == '\n' || c == '\r' || isHan(c), "意外字符", c)
	}
}

func TestSTCharactersEmbedMatchesData(t *testing.T) {
	src, err := os.ReadFile(dataPath(t, "STCharacters.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, []byte(stCharacters)) {
		t.Fatal("go/hangewubi/STCharacters.txt 与 data/STCharacters.txt 不一致，请重新拷贝")
	}
}

func TestIsHanRanges(t *testing.T) {
	for _, c := range []rune{0x3400, 0x4DBF, 0x4E00, 0x9FFF, 0xF900, 0xFAFF, 0x20000, 0x2FA1F, 0x30000, 0x323AF} {
		assertTrue(t, isHan(c), c)
	}
	for _, c := range []rune{0x33FF, 0x4DC0, 0x4DFF, 0xA000, 0xF8FF, 0xFB00, 0x1FFFF, 0x2FA20, 0x2FFFF, 0x323B0, 'a', '，'} {
		assertTrue(t, !isHan(c), c)
	}
}
