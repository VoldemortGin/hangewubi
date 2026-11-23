//go:build !hangewubi_testpanic

package main

// testPanic 在正式构建中为空操作；仅 hangewubi_testpanic 测试构建会注入 panic（见 testpanic_on.go）
func testPanic(string) {}
