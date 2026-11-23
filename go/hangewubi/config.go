// 对应 src/config.rs
package hangewubi

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Config 引擎配置（字段与默认值同 Rust 版；路径类 Option<PathBuf> 用 *string，nil 即 None）
type Config struct {
	// CandidateCount 候选词显示数量
	CandidateCount int
	// AutoCommitOnUniqueFour 四码唯一自动上屏
	AutoCommitOnUniqueFour bool
	// WildcardZEnabled Z 键万能键开关
	WildcardZEnabled bool
	// PhraseFirst 词组优先（false 则单字优先）
	PhraseFirst bool
	// AutoCommitFirstFive 五码首选自动上屏
	AutoCommitFirstFive bool
	// EnterKeyAction Enter 键行为：0=输出编码, 1=清除, 2=不处理
	EnterKeyAction uint8
	// EmptyCodeAction 空码行为：0=转临时英文, 1=提示音, 2=不处理
	EmptyCodeAction uint8
	// DictPath 码表文件路径
	DictPath *string
	// UserDictPath 用户词典路径
	UserDictPath *string
	// PinyinMixedEnabled 五笔拼音混合输入开关
	PinyinMixedEnabled bool
	// PinyinDictPath 拼音词典路径
	PinyinDictPath *string
	// CodeHint 逐码提示：开=候选含前缀匹配补充的更长编码条目并带编码提示；关=只显示精确匹配
	CodeHint bool
	// CommonCharsOnly 仅常用字：开=候选中含 GB2312 之外汉字的条目被过滤；关=显示全部
	CommonCharsOnly bool
	// AutoPhrase 自动造词：开=连续逐字上屏的 2–4 字码表外词组出现第 2 次时自动作为自造词入库；默认关
	AutoPhrase bool
	// Association 词语联想：开=五笔上屏汉字后，候选列出以其开头的更长词条的后续部分；默认关
	Association bool
}

// DefaultConfig 默认配置（对应 Rust impl Default for Config；TOML 缺省字段也取这些值）
func DefaultConfig() Config {
	return Config{
		CandidateCount:         5,
		AutoCommitOnUniqueFour: true,
		WildcardZEnabled:       true,
		PhraseFirst:            true,
		AutoCommitFirstFive:    true,
		CodeHint:               true,
	}
}

// LoadConfig 从 TOML 文件加载配置。
// 只支持本配置用到的 TOML 子集：顶层 `键 = 值`（布尔 / 整数 / 单行基本或字面字符串）、注释与空行；
// 未知键忽略（同 serde 默认），出现表头 `[...]` 后的内容视为未知表整体忽略。
func LoadConfig(path string) (Config, error) {
	content, err := readUTF8File(path)
	if err != nil {
		return Config{}, err
	}
	return parseConfigTOML(content)
}

// Save 以 toml::to_string_pretty 同款格式写出配置（None 路径不写）
func (c *Config) Save(path string) error {
	return os.WriteFile(path, []byte(c.TOML()), 0o666)
}

// TOML 序列化为 TOML 文本（字段顺序与 Rust 结构体声明一致）
func (c *Config) TOML() string {
	var b strings.Builder
	line := func(k, v string) { b.WriteString(k + " = " + v + "\n") }
	bl := strconv.FormatBool
	line("candidate_count", strconv.Itoa(c.CandidateCount))
	line("auto_commit_on_unique_four", bl(c.AutoCommitOnUniqueFour))
	line("wildcard_z_enabled", bl(c.WildcardZEnabled))
	line("phrase_first", bl(c.PhraseFirst))
	line("auto_commit_first_five", bl(c.AutoCommitFirstFive))
	line("enter_key_action", strconv.Itoa(int(c.EnterKeyAction)))
	line("empty_code_action", strconv.Itoa(int(c.EmptyCodeAction)))
	if c.DictPath != nil {
		line("dict_path", tomlString(*c.DictPath))
	}
	if c.UserDictPath != nil {
		line("user_dict_path", tomlString(*c.UserDictPath))
	}
	line("pinyin_mixed_enabled", bl(c.PinyinMixedEnabled))
	if c.PinyinDictPath != nil {
		line("pinyin_dict_path", tomlString(*c.PinyinDictPath))
	}
	line("code_hint", bl(c.CodeHint))
	line("common_chars_only", bl(c.CommonCharsOnly))
	line("auto_phrase", bl(c.AutoPhrase))
	line("association", bl(c.Association))
	return b.String()
}

// tomlString 字符串表示：无需转义用基本字符串；含 `"` 或 `\` 且无 `'`、无控制字符时用字面字符串；
// 否则用转义的基本字符串
func tomlString(s string) string {
	hasCtl := strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
	needEscape := hasCtl || strings.ContainsAny(s, `"\`)
	if !needEscape {
		return `"` + s + `"`
	}
	if !hasCtl && !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func parseConfigTOML(content string) (Config, error) {
	cfg := DefaultConfig()
	seen := map[string]bool{}
	for n, raw := range rustLines(content) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			// 未知表：Rust 端作为未知字段忽略
			break
		}
		key, rest, ok := strings.Cut(line, "=")
		if !ok {
			return cfg, fmt.Errorf("TOML 第 %d 行：缺少 `=`", n+1)
		}
		key = strings.TrimSpace(key)
		if seen[key] {
			return cfg, fmt.Errorf("TOML 第 %d 行：重复的键 `%s`", n+1, key)
		}
		seen[key] = true
		val, err := parseTOMLValue(strings.TrimSpace(rest))
		if err != nil {
			return cfg, fmt.Errorf("TOML 第 %d 行：%w", n+1, err)
		}
		if err := assignConfig(&cfg, key, val); err != nil {
			return cfg, fmt.Errorf("TOML 第 %d 行：%w", n+1, err)
		}
	}
	return cfg, nil
}

func assignConfig(cfg *Config, key string, val any) error {
	boolField := map[string]*bool{
		"auto_commit_on_unique_four": &cfg.AutoCommitOnUniqueFour,
		"wildcard_z_enabled":         &cfg.WildcardZEnabled,
		"phrase_first":               &cfg.PhraseFirst,
		"auto_commit_first_five":     &cfg.AutoCommitFirstFive,
		"pinyin_mixed_enabled":       &cfg.PinyinMixedEnabled,
		"code_hint":                  &cfg.CodeHint,
		"common_chars_only":          &cfg.CommonCharsOnly,
		"auto_phrase":                &cfg.AutoPhrase,
		"association":                &cfg.Association,
	}
	strField := map[string]**string{
		"dict_path":        &cfg.DictPath,
		"user_dict_path":   &cfg.UserDictPath,
		"pinyin_dict_path": &cfg.PinyinDictPath,
	}
	if p, ok := boolField[key]; ok {
		v, ok := val.(bool)
		if !ok {
			return fmt.Errorf("`%s` 应为布尔值", key)
		}
		*p = v
		return nil
	}
	if p, ok := strField[key]; ok {
		v, ok := val.(string)
		if !ok {
			return fmt.Errorf("`%s` 应为字符串", key)
		}
		*p = &v
		return nil
	}
	switch key {
	case "candidate_count", "enter_key_action", "empty_code_action":
		v, ok := val.(int64)
		if !ok {
			return fmt.Errorf("`%s` 应为整数", key)
		}
		if key == "candidate_count" {
			if v < 0 {
				return fmt.Errorf("`%s` 超出范围", key)
			}
			cfg.CandidateCount = int(v)
			return nil
		}
		if v < 0 || v > 255 {
			return fmt.Errorf("`%s` 超出 u8 范围", key)
		}
		if key == "enter_key_action" {
			cfg.EnterKeyAction = uint8(v)
		} else {
			cfg.EmptyCodeAction = uint8(v)
		}
	}
	// 未知键：忽略
	return nil
}

// parseTOMLValue 解析单行值（布尔 / 整数 / 基本字符串 / 字面字符串），允许尾随 `# 注释`
func parseTOMLValue(s string) (any, error) {
	trailing := func(rest string) error {
		rest = strings.TrimSpace(rest)
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return fmt.Errorf("值后有多余内容 %q", rest)
		}
		return nil
	}
	switch {
	case strings.HasPrefix(s, `"""`) || strings.HasPrefix(s, "'''"):
		return nil, fmt.Errorf("不支持多行字符串")
	case strings.HasPrefix(s, "'"):
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return nil, fmt.Errorf("字面字符串未闭合")
		}
		return s[1 : 1+end], trailing(s[2+end:])
	case strings.HasPrefix(s, `"`):
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			c := s[i]
			switch c {
			case '"':
				return b.String(), trailing(s[i+1:])
			case '\\':
				i++
				if i >= len(s) {
					return nil, fmt.Errorf("基本字符串未闭合")
				}
				switch s[i] {
				case 'b':
					b.WriteByte('\b')
				case 't':
					b.WriteByte('\t')
				case 'n':
					b.WriteByte('\n')
				case 'f':
					b.WriteByte('\f')
				case 'r':
					b.WriteByte('\r')
				case '"':
					b.WriteByte('"')
				case '\\':
					b.WriteByte('\\')
				case 'u', 'U':
					width := 4
					if s[i] == 'U' {
						width = 8
					}
					if i+width >= len(s) {
						return nil, fmt.Errorf("转义序列不完整")
					}
					v, err := strconv.ParseUint(s[i+1:i+1+width], 16, 32)
					if err != nil || !utf8.ValidRune(rune(v)) {
						return nil, fmt.Errorf("非法 Unicode 转义")
					}
					b.WriteRune(rune(v))
					i += width
				default:
					return nil, fmt.Errorf("非法转义 \\%c", s[i])
				}
			default:
				b.WriteByte(c)
			}
		}
		return nil, fmt.Errorf("基本字符串未闭合")
	}
	token, _, _ := strings.Cut(s, "#")
	token = strings.TrimSpace(token)
	switch token {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	digits := strings.TrimLeft(token, "+-")
	if len(digits) > 1 && digits[0] == '0' && digits[1] >= '0' && digits[1] <= '9' {
		return nil, fmt.Errorf("整数不得有前导零")
	}
	v, err := strconv.ParseInt(token, 0, 64)
	if err != nil {
		return nil, fmt.Errorf("无法解析的值 %q", token)
	}
	return v, nil
}
