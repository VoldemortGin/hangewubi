// 对应 src/bin/replay.rs
//
// 晗戈五笔 · 确定性对拍回放器（Go 侧）。脚本格式与输出格式规范见 src/bin/replay.rs 顶部注释；
// 本程序对同一脚本必须输出与 Rust 回放器逐字节相同的 stdout。
// Rust 侧逐个调用 hangewubi::ffi 的 C-ABI 入口，这里对应地调用 hangewubi.Session 的同名方法。
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/VoldemortGin/hangewubi/go/hangewubi"
)

// dictPathKind 用户词典路径参数的种类
type dictPathKind int

const (
	pathSaved   dictPathKind = iota // 私有目录下的 user_dict.json
	pathMissing                     // 私有目录下不存在的文件
	pathBad                         // 私有目录下不存在的子目录里的文件
	pathNull                        // NULL 指针
	pathLiteral                     // 相对仓库根的路径（仅 load）
)

// dictPath 用户词典路径参数
type dictPath struct {
	kind    dictPathKind
	literal []byte
}

// step 一个已解析的脚本步骤；args 为按命令类型解析后的参数
type step struct {
	lineNo int
	echo   string
	cmd    string
	strs   [][]byte // str? 参数（nil = NULL）
	byteV  byte
	bools  []bool
	u8s    []uint8
	usize  uint64
	path   dictPath
}

// ==================== 脚本解析 ====================

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// unescape 按 §2 反转义一个 token
func unescape(raw string) ([]byte, error) {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		b := raw[i]
		if b != '\\' {
			out = append(out, b)
			i++
			continue
		}
		if i+1 >= len(raw) {
			return nil, fmt.Errorf("token 末尾孤立的反斜杠: %s", raw)
		}
		switch next := raw[i+1]; next {
		case '\\':
			out = append(out, '\\')
		case 's':
			out = append(out, ' ')
		case 't':
			out = append(out, '\t')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case '-':
			out = append(out, '-')
		case 'e':
		case 'x':
			if i+4 > len(raw) || !isHex(raw[i+2]) || !isHex(raw[i+3]) {
				return nil, fmt.Errorf("\\x 后需恰好 2 位十六进制: %s", raw)
			}
			v, _ := strconv.ParseUint(raw[i+2:i+4], 16, 8)
			out = append(out, byte(v))
			i += 4
			continue
		default:
			return nil, fmt.Errorf("未知转义 \\%c: %s", next, raw)
		}
		i += 2
	}
	return out, nil
}

func parseOptStr(raw string) ([]byte, error) {
	if raw == "-" {
		return nil, nil
	}
	b, err := unescape(raw)
	if err != nil {
		return nil, err
	}
	if b == nil {
		b = []byte{}
	}
	return b, nil
}

func parseByte(raw string) (byte, error) {
	b, err := unescape(raw)
	if err != nil {
		return 0, err
	}
	if len(b) != 1 {
		return 0, fmt.Errorf("byte 参数须恰好 1 个字节: %s", raw)
	}
	return b[0], nil
}

func parseBool(raw string) (bool, error) {
	switch raw {
	case "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, fmt.Errorf("bool 参数须为 0 或 1: %s", raw)
}

func parseUint(raw string, bits int) (uint64, error) {
	if raw == "" {
		return 0, fmt.Errorf("整数参数须为十进制数字: %s", raw)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("整数参数须为十进制数字: %s", raw)
		}
	}
	v, err := strconv.ParseUint(raw, 10, bits)
	if err != nil {
		return 0, fmt.Errorf("整数参数越界: %s", raw)
	}
	return v, nil
}

func parseSavePath(raw string) (dictPath, error) {
	switch raw {
	case "@saved":
		return dictPath{kind: pathSaved}, nil
	case "@bad":
		return dictPath{kind: pathBad}, nil
	case "-":
		return dictPath{kind: pathNull}, nil
	}
	return dictPath{}, fmt.Errorf("save_user_dict 只接受 @saved/@bad/-: %s", raw)
}

func parseLoadPath(raw string) (dictPath, error) {
	switch raw {
	case "@saved":
		return dictPath{kind: pathSaved}, nil
	case "@missing":
		return dictPath{kind: pathMissing}, nil
	case "@bad":
		return dictPath{kind: pathBad}, nil
	case "-":
		return dictPath{kind: pathNull}, nil
	}
	b, err := unescape(raw)
	if err != nil {
		return dictPath{}, err
	}
	return dictPath{kind: pathLiteral, literal: b}, nil
}

// 命令表：命令名 → 参数签名。s=str?，b=byte，B=bool，u=u8，z=usize
var signatures = map[string]string{
	"init":                  "s",
	"init_pinyin":           "ss",
	"has_pinyin":            "",
	"key":                   "b",
	"space":                 "",
	"number":                "u",
	"backspace":             "",
	"escape":                "",
	"enter":                 "",
	"punct":                 "b",
	"semicolon":             "",
	"quote":                 "",
	"next_page":             "",
	"prev_page":             "",
	"toggle_mode":           "",
	"toggle_chinese_punct":  "",
	"get_chinese_punct":     "",
	"set_chinese_punct":     "B",
	"toggle_full_width":     "",
	"get_full_width":        "",
	"toggle_traditional":    "",
	"set_traditional":       "B",
	"get_traditional":       "",
	"take_beep":             "",
	"get_mode":              "",
	"get_buffer":            "",
	"get_candidates":        "",
	"get_candidate_hint":    "z",
	"set_code_hint":         "B",
	"set_common_chars_only": "B",
	"set_auto_phrase":       "B",
	"set_association":       "B",
	"is_associating":        "",
	"break_auto_phrase":     "",
	"preview_word_code":     "s",
	"add_custom_word":       "s",
	"remove_custom_word":    "ss",
	"list_custom_words":     "",
	"set_config":            "BBuuuB",
	"add_user_word":         "ss",
}

// parseOp 解析一行命令（已切好 token），结果填入 st
func parseOp(st *step, cmd string, args []string) error {
	st.cmd = cmd
	switch cmd {
	case "save_user_dict":
		switch len(args) {
		case 0:
			st.path = dictPath{kind: pathSaved}
			return nil
		case 1:
			p, err := parseSavePath(args[0])
			st.path = p
			return err
		}
		return fmt.Errorf("save_user_dict 需要 0 或 1 个参数，实际 %d", len(args))
	case "load_user_dict":
		if len(args) != 1 {
			return fmt.Errorf("%s 需要 1 个参数，实际 %d", cmd, len(args))
		}
		p, err := parseLoadPath(args[0])
		st.path = p
		return err
	}
	sig, ok := signatures[cmd]
	if !ok {
		return fmt.Errorf("未知命令: %s", cmd)
	}
	if len(args) != len(sig) {
		return fmt.Errorf("%s 需要 %d 个参数，实际 %d", cmd, len(sig), len(args))
	}
	for i, kind := range []byte(sig) {
		raw := args[i]
		switch kind {
		case 's':
			v, err := parseOptStr(raw)
			if err != nil {
				return err
			}
			st.strs = append(st.strs, v)
		case 'b':
			v, err := parseByte(raw)
			if err != nil {
				return err
			}
			st.byteV = v
		case 'B':
			v, err := parseBool(raw)
			if err != nil {
				return err
			}
			st.bools = append(st.bools, v)
		case 'u':
			v, err := parseUint(raw, 8)
			if err != nil {
				return err
			}
			st.u8s = append(st.u8s, uint8(v))
		case 'z':
			v, err := parseUint(raw, 64)
			if err != nil {
				return err
			}
			st.usize = v
		}
	}
	return nil
}

func isBlank(r rune) bool { return r == ' ' || r == '\t' }

// parseScript 解析整个脚本；任何一行非法即整体失败
func parseScript(content []byte) ([]step, error) {
	if !utf8.Valid(content) {
		return nil, errors.New("脚本不是合法 UTF-8")
	}
	var steps []step
	for idx, rawLine := range strings.Split(string(content), "\n") {
		lineNo := idx + 1
		line := strings.TrimSuffix(rawLine, "\r")
		line = strings.Trim(line, " \t")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for i := 0; i < len(line); i++ {
			if b := line[i]; b != '\t' && (b < 0x20 || b == 0x7f) {
				return nil, fmt.Errorf("第 %d 行含控制字符", lineNo)
			}
		}
		tokens := strings.FieldsFunc(line, isBlank)
		st := step{lineNo: lineNo, echo: strings.Join(tokens, " ")}
		if err := parseOp(&st, tokens[0], tokens[1:]); err != nil {
			return nil, fmt.Errorf("第 %d 行: %v", lineNo, err)
		}
		steps = append(steps, st)
	}
	return steps, nil
}

// ==================== 输出 ====================

// escapeBytes §4.1 引号内转义（不含外层引号）
func escapeBytes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			fmt.Fprintf(&b, "\\x%02x", s[i])
			i++
			continue
		}
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// q 打印 C 字符串：ok=false 为 NULL，否则 "..."
func q(s string, ok bool) string {
	if !ok {
		return "NULL"
	}
	return `"` + escapeBytes(s) + `"`
}

var actionNames = map[hangewubi.ActionKind]string{
	hangewubi.ActionCommit:           "COMMIT",
	hangewubi.ActionUpdateCandidates: "UPDATE_CANDIDATES",
	hangewubi.ActionReset:            "RESET",
	hangewubi.ActionUnhandled:        "UNHANDLED",
}

// fmtResult FfiResult 的文本形式：仅 COMMIT 的 text 非 NULL
func fmtResult(r hangewubi.Result) string {
	return actionNames[r.Action] + " " + q(r.Text, r.Action == hangewubi.ActionCommit)
}

// cArg 转成 C 字符串参数：nil = NULL；否则截断到第一个 NUL
func cArg(b []byte) *string {
	if b == nil {
		return nil
	}
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	s := string(b)
	return &s
}

// canonicalDict 用户词典文件规范化（§4.5）：解析后按编码字节序以 serde_json pretty 格式重排输出
func canonicalDict(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "<unparseable>"
	}
	dict, err := hangewubi.ParseUserDictJSON(data)
	if err != nil {
		return "<unparseable>"
	}
	return string(dict.MarshalJSONPretty())
}

// ==================== 执行 ====================

type replayer struct {
	s                   *hangewubi.Session
	saved, missing, bad string
	out                 []string
}

func (r *replayer) dictPath(p dictPath) *string {
	var path string
	switch p.kind {
	case pathSaved:
		path = r.saved
	case pathMissing:
		path = r.missing
	case pathBad:
		path = r.bad
	case pathNull:
		return nil
	case pathLiteral:
		return cArg(p.literal)
	}
	return cArg([]byte(path))
}

func (r *replayer) ret(v any) {
	r.out = append(r.out, fmt.Sprintf("  ret %v", v))
}

func (r *replayer) run(st *step) {
	s := r.s
	switch st.cmd {
	case "init":
		r.ret(s.Init(cArg(st.strs[0])))
	case "init_pinyin":
		r.ret(s.InitWithPinyin(cArg(st.strs[0]), cArg(st.strs[1])))
	case "has_pinyin":
		r.ret(s.HasPinyin())
	case "key":
		r.ret(fmtResult(s.HandleKey(st.byteV)))
	case "space":
		r.ret(fmtResult(s.HandleSpace()))
	case "number":
		r.ret(fmtResult(s.HandleNumber(st.u8s[0])))
	case "backspace":
		r.ret(fmtResult(s.HandleBackspace()))
	case "escape":
		r.ret(fmtResult(s.HandleEscape()))
	case "enter":
		r.ret(fmtResult(s.HandleEnter()))
	case "punct":
		r.ret(fmtResult(s.HandlePunctuation(st.byteV)))
	case "semicolon":
		r.ret(fmtResult(s.HandleSemicolon()))
	case "quote":
		r.ret(fmtResult(s.HandleQuote()))
	case "next_page":
		r.ret(fmtResult(s.NextPage()))
	case "prev_page":
		r.ret(fmtResult(s.PrevPage()))
	case "toggle_mode":
		s.ToggleMode()
		r.ret("void")
	case "toggle_chinese_punct":
		r.ret(s.ToggleChinesePunct())
	case "get_chinese_punct":
		r.ret(s.GetChinesePunct())
	case "set_chinese_punct":
		s.SetChinesePunct(st.bools[0])
		r.ret("void")
	case "toggle_full_width":
		r.ret(s.ToggleFullWidth())
	case "get_full_width":
		r.ret(s.GetFullWidth())
	case "toggle_traditional":
		r.ret(s.ToggleTraditional())
	case "set_traditional":
		s.SetTraditional(st.bools[0])
		r.ret("void")
	case "get_traditional":
		r.ret(s.GetTraditional())
	case "take_beep":
		r.ret(s.TakeBeep())
	case "get_mode":
		r.ret(s.GetMode())
	case "get_buffer":
		r.ret(q(s.GetBuffer()))
	case "get_candidates":
		list := s.GetCandidates()
		r.ret(fmt.Sprintf("list %d", len(list)))
		for i, c := range list {
			r.out = append(r.out, fmt.Sprintf("  ret.%d %s code=%s user=%t", i, q(c.Text, true), q(c.Code, true), c.IsUser))
		}
	case "get_candidate_hint":
		r.ret(q(s.GetCandidateHint(uint(st.usize))))
	case "set_code_hint":
		s.SetCodeHint(st.bools[0])
		r.ret("void")
	case "set_common_chars_only":
		s.SetCommonCharsOnly(st.bools[0])
		r.ret("void")
	case "set_auto_phrase":
		s.SetAutoPhrase(st.bools[0])
		r.ret("void")
	case "set_association":
		s.SetAssociation(st.bools[0])
		r.ret("void")
	case "is_associating":
		r.ret(s.IsAssociating())
	case "break_auto_phrase":
		s.BreakAutoPhrase()
		r.ret("void")
	case "preview_word_code":
		r.ret(q(s.PreviewWordCode(cArg(st.strs[0]))))
	case "add_custom_word":
		r.ret(s.AddCustomWord(cArg(st.strs[0])))
	case "remove_custom_word":
		r.ret(s.RemoveCustomWord(cArg(st.strs[0]), cArg(st.strs[1])))
	case "list_custom_words":
		r.ret(q(s.ListCustomWords()))
	case "set_config":
		b, u := st.bools, st.u8s
		s.SetConfig(b[0], b[1], u[0], u[1], u[2], b[2])
		r.ret("void")
	case "add_user_word":
		s.AddUserWord(cArg(st.strs[0]), cArg(st.strs[1]))
		r.ret("void")
	case "save_user_dict":
		p := r.dictPath(st.path)
		ok := s.SaveUserDict(p)
		r.ret(ok)
		if ok {
			for _, line := range strings.Split(canonicalDict(*p), "\n") {
				r.out = append(r.out, "  file | "+line)
			}
		}
	case "load_user_dict":
		r.ret(s.LoadUserDict(r.dictPath(st.path)))
	}
}

// snapshot §4.4 状态快照（不调用 TakeBeep）
func (r *replayer) snapshot() {
	s := r.s
	mode := s.GetMode()
	buffer := q(s.GetBuffer())
	assoc := s.IsAssociating()
	pinyin := s.HasPinyin()
	cpunct := s.GetChinesePunct()
	fullw := s.GetFullWidth()
	trad := s.GetTraditional()
	r.out = append(r.out, fmt.Sprintf("  state mode=%d buffer=%s assoc=%t pinyin=%t cpunct=%t fullw=%t trad=%t",
		mode, buffer, assoc, pinyin, cpunct, fullw, trad))
	for i, c := range s.GetCandidates() {
		hint := q(s.GetCandidateHint(uint(i)))
		r.out = append(r.out, fmt.Sprintf("  cand.%d %s code=%s user=%t hint=%s",
			i, q(c.Text, true), q(c.Code, true), c.IsUser, hint))
	}
}

// makePrivateDir 进程私有临时目录（结束时删除）
func makePrivateDir() (string, error) {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("hangewubi-replay-%d-%d", os.Getpid(), time.Now().UnixNano()))
	return dir, os.MkdirAll(dir, 0o777)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "用法: replay <脚本路径>（工作目录须为仓库根）")
		os.Exit(2)
	}
	script := os.Args[1]
	content, err := os.ReadFile(script)
	if err != nil {
		fmt.Fprintf(os.Stderr, "非法脚本 %s: 读取脚本失败 %s: %v\n", script, script, err)
		os.Exit(2)
	}
	steps, err := parseScript(content)
	if err != nil {
		fmt.Fprintf(os.Stderr, "非法脚本 %s: %v\n", script, err)
		os.Exit(2)
	}
	dir, err := makePrivateDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "创建私有临时目录失败: %v\n", err)
		os.Exit(2)
	}

	r := &replayer{
		s:       hangewubi.NewSession(),
		saved:   filepath.Join(dir, "user_dict.json"),
		missing: filepath.Join(dir, "missing.json"),
		bad:     filepath.Join(dir, "no_such_dir", "user_dict.json"),
	}
	w := bufio.NewWriter(os.Stdout)
	ioOK := true
	for n := range steps {
		st := &steps[n]
		r.out = append(r.out, fmt.Sprintf("#%d L%d %s", n+1, st.lineNo, st.echo))
		r.run(st)
		r.snapshot()
		for _, line := range r.out {
			if _, err := w.WriteString(line + "\n"); err != nil {
				ioOK = false
			}
		}
		r.out = r.out[:0]
	}
	if err := w.Flush(); err != nil {
		ioOK = false
	}
	_ = os.RemoveAll(dir)
	if !ioOK {
		os.Exit(1)
	}
}
