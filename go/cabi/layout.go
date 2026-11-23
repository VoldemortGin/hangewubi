package main

/*
#include "hangewubi.h"
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

// layoutReport 以 cgo 视角打印契约头中结构体 / 枚举的布局，格式与 tests/abi/layout.c 相同
func layoutReport() string {
	var b strings.Builder
	size := func(name string, s, a uintptr) { fmt.Fprintf(&b, "sizeof %s %d align %d\n", name, s, a) }
	off := func(name string, o, s uintptr) { fmt.Fprintf(&b, "offsetof %s %d size %d\n", name, o, s) }
	enum := func(name string, v int) { fmt.Fprintf(&b, "enum %s %d\n", name, v) }

	var action C.FfiAction
	size("FfiAction", unsafe.Sizeof(action), unsafe.Alignof(action))
	enum("FFI_ACTION_COMMIT", int(C.FFI_ACTION_COMMIT))
	enum("FFI_ACTION_UPDATE_CANDIDATES", int(C.FFI_ACTION_UPDATE_CANDIDATES))
	enum("FFI_ACTION_RESET", int(C.FFI_ACTION_RESET))
	enum("FFI_ACTION_UNHANDLED", int(C.FFI_ACTION_UNHANDLED))

	var r C.FfiResult
	size("FfiResult", unsafe.Sizeof(r), unsafe.Alignof(r))
	off("FfiResult.action", unsafe.Offsetof(r.action), unsafe.Sizeof(r.action))
	off("FfiResult.text", unsafe.Offsetof(r.text), unsafe.Sizeof(r.text))

	var c C.FfiCandidate
	size("FfiCandidate", unsafe.Sizeof(c), unsafe.Alignof(c))
	off("FfiCandidate.text", unsafe.Offsetof(c.text), unsafe.Sizeof(c.text))
	off("FfiCandidate.code", unsafe.Offsetof(c.code), unsafe.Sizeof(c.code))
	off("FfiCandidate.is_user", unsafe.Offsetof(c.is_user), unsafe.Sizeof(c.is_user))

	var l C.FfiCandidateList
	size("FfiCandidateList", unsafe.Sizeof(l), unsafe.Alignof(l))
	off("FfiCandidateList.candidates", unsafe.Offsetof(l.candidates), unsafe.Sizeof(l.candidates))
	off("FfiCandidateList.count", unsafe.Offsetof(l.count), unsafe.Sizeof(l.count))
	return b.String()
}
