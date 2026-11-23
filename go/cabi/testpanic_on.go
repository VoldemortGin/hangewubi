//go:build hangewubi_testpanic

package main

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

// 仅测试构建：环境变量 HANGEWUBI_TEST_PANIC=<入口名>@<N> 让该入口第 N 次调用时在真实操作之后、
// 返回之前 panic（省略 @N 即每次都 panic），用于验证 panic 不越过 C 边界。
var (
	panicMu    sync.Mutex
	panicName  string
	panicNth   int
	panicCalls int
)

func init() {
	spec := os.Getenv("HANGEWUBI_TEST_PANIC")
	name, nth, found := strings.Cut(spec, "@")
	panicName = name
	if found {
		panicNth, _ = strconv.Atoi(nth)
	}
}

func testPanic(name string) {
	if name != panicName {
		return
	}
	panicMu.Lock()
	panicCalls++
	hit := panicNth == 0 || panicCalls == panicNth
	panicMu.Unlock()
	if hit {
		panic("hangewubi_testpanic: injected panic in " + name)
	}
}
