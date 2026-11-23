package main

import (
	"os"
	"strings"
	"testing"
)

// TestLayout 检查 cgo 视角下的契约结构体布局；设置 HANGEWUBI_LAYOUT_OUT 时把报告写到该文件，
// 供 scripts/check_go_abi.sh 与 tests/abi/layout.c 的输出逐字节比对。
func TestLayout(t *testing.T) {
	report := layoutReport()
	for _, want := range []string{"sizeof FfiResult 16 align 8", "sizeof FfiCandidate 24 align 8", "sizeof FfiCandidateList 16 align 8"} {
		if !strings.Contains(report, want) {
			t.Errorf("布局报告缺少 %q：\n%s", want, report)
		}
	}
	if out := os.Getenv("HANGEWUBI_LAYOUT_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(report), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
