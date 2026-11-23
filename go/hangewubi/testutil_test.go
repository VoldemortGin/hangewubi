// 测试公共辅助（定位仓库根、断言工具）
package hangewubi

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// repoRoot 从当前目录向上查找仓库根（含 Cargo.toml 与 data/wubi86.txt）；找不到返回 ""
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if fileExists(filepath.Join(dir, "Cargo.toml")) && fileExists(filepath.Join(dir, "data", "wubi86.txt")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// dataPath 返回仓库 data/ 下的文件路径；找不到仓库根时 t.Skip
func dataPath(t *testing.T, name string) string {
	t.Helper()
	root := repoRoot()
	if root == "" {
		t.Skip("未找到仓库根（data/wubi86.txt），跳过真实数据测试")
	}
	return filepath.Join(root, "data", name)
}

func assertEq[T any](t *testing.T, got, want T, msg ...any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("不相等 %v\n got: %#v\nwant: %#v", msg, got, want)
	}
}

func assertTrue(t *testing.T, cond bool, msg ...any) {
	t.Helper()
	if !cond {
		t.Fatalf("断言失败 %v", msg)
	}
}

func ptr(s string) *string { return &s }
