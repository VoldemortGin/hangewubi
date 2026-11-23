"""生成 Rust / Go 对拍用的随机回放脚本。

用法（从仓库根运行）：python3 scripts/gen_replay_scripts.py
输出：tests/replay/random/*.txt（先清空该目录下旧的 *.txt）。
脚本格式见 src/bin/replay.rs 顶部规范。生成器只用 random.Random(seed)，
同一版本的本脚本与数据文件反复运行得到逐字节相同的结果；产物随仓库提交。
"""

import random
from collections.abc import Callable
from dataclasses import dataclass, field
from pathlib import Path

ROOT_DIR = Path(__file__).resolve().parent.parent
WUBI_PATH = 'data/wubi86.txt'
PINYIN_PATH = 'data/pinyin.txt'
OUT_DIR = ROOT_DIR / 'tests' / 'replay' / 'random'
FIXTURES = [
    'tests/replay/fixtures/user_dict_basic.json',
    'tests/replay/fixtures/user_dict_legacy.json',
    'tests/replay/fixtures/user_dict_malformed.json',
]
SCRIPTS_PER_PROFILE = 12
MIN_STEPS = 300
MAX_STEPS = 420

# src/punctuation.rs 的全部映射键，外加若干映射外的 ASCII 符号与非标点字节
PUNCTS = [',', '.', '?', '!', ':', ';', '\\\\', '~', '@', '#', '%', '&', '*',
          '-', '_', '+', '=', '$', '^', '"', "'", '(', ')', '[', ']', '{',
          '}', '<', '>']
OTHER_PUNCTS = ['`', '|', '/', 'a', '1', '\\s', '\\x00', '\\x80']
WUBI_KEYS = 'abcdefghijklmnopqrstuvwxy'


@dataclass
class Data:
    """码表抽样数据"""

    codes: list[str]
    single_chars: list[tuple[str, str]]
    words: list[str]
    full_code: dict[str, str]
    syllables: list[str]
    short_codes: list[str]


def load_tsv(path: str) -> list[tuple[str, str, int]]:
    rows: list[tuple[str, str, int]] = []
    with open(ROOT_DIR / path, encoding='utf-8') as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith('#'):
                continue
            parts = line.split('\t')
            if len(parts) < 2:
                continue
            try:
                weight = int(parts[2]) if len(parts) > 2 else 100
            except ValueError:
                weight = 100
            rows.append((parts[0], parts[1], min(weight, 4096)))
    return rows


def is_han(c: str) -> bool:
    o = ord(c)
    return (0x3400 <= o <= 0x4DBF or 0x4E00 <= o <= 0x9FFF
            or 0xF900 <= o <= 0xFAFF or 0x20000 <= o <= 0x2FA1F
            or 0x30000 <= o <= 0x323AF)


def load_data() -> Data:
    wubi = load_tsv(WUBI_PATH)
    # 与 dict.rs full_code_of 同口径：最长编码，等长取权重高者，再取先出现者
    best: dict[str, tuple[int, int, str]] = {}
    for code, text, weight in wubi:
        old = best.get(text)
        if old is None or (len(code), weight) > (old[0], old[1]):
            best[text] = (len(code), weight, code)
    full_code = {t: v[2] for t, v in best.items()}
    codes = [c for c, _, _ in wubi if all(ch in WUBI_KEYS for ch in c)]
    single_chars = sorted(
        (t, full_code[t]) for t in full_code
        if len(t) == 1 and is_han(t) and all(ch in WUBI_KEYS for ch in full_code[t])
    )
    words = [t for _, t, _ in wubi if len(t) >= 2 and all(is_han(c) for c in t)]
    syllables = sorted({c for c, _, _ in load_tsv(PINYIN_PATH) if c.isalpha() and len(c) <= 6})
    short_codes = sorted({c for c in codes if len(c) <= 2})
    return Data(codes, single_chars, words, full_code, syllables, short_codes)


def phrase_code(data: Data, word: str) -> str | None:
    """与 dict.rs phrase_code 同规则的造词编码（用于生成可删除成功的 remove 命令）"""
    if not word or not all(is_han(c) for c in word):
        return None
    n = len(word)
    if n == 1:
        return data.full_code.get(word)
    picks = {2: [(0, 2), (1, 2)], 3: [(0, 1), (1, 1), (2, 2)]}.get(
        n, [(0, 1), (1, 1), (2, 1), (n - 1, 1)])
    code = ''
    for i, take in picks:
        full = data.full_code.get(word[i])
        if full is None or len(full) < take:
            return None
        code += full[:take]
    return code


@dataclass
class Profile:
    """配置组合：脚本开头的初始化与设置，以及动作权重调整"""

    name: str
    setup: Callable[[random.Random, 'Gen'], list[str]]
    weights: dict[str, float] = field(default_factory=dict)
    has_pinyin: bool = True


class Gen:
    """单条脚本生成器"""

    def __init__(self, rng: random.Random, data: Data, profile: Profile) -> None:
        self.rng = rng
        self.data = data
        self.profile = profile
        self.lines: list[str] = []
        self.custom: list[str] = []

    def emit(self, *lines: str) -> None:
        self.lines.extend(lines)

    def keys(self, code: str) -> None:
        self.emit(*(f'key {c}' for c in code))

    def random_word(self) -> str:
        """码表外的随机汉字组合（大多可编码），偶尔为码表词或含非汉字"""
        r = self.rng.random()
        if r < 0.15:
            return self.rng.choice(self.data.words)
        if r < 0.2:
            return self.rng.choice(['晗x', 'abc', '晗\\s戈', '\\e', '-', '\\-'])
        n = self.rng.choice([2, 2, 3, 4, 5])
        return ''.join(self.rng.choice(self.data.single_chars)[0] for _ in range(n))

    def select(self) -> None:
        r = self.rng.random()
        if r < 0.45:
            self.emit('space')
        elif r < 0.65:
            self.emit(f'number {self.rng.randint(1, 9)}')
        elif r < 0.72:
            self.emit('semicolon')
        elif r < 0.78:
            self.emit('quote')
        elif r < 0.84:
            self.emit(f'punct {self.rng.choice(PUNCTS)}')
        elif r < 0.9:
            self.emit('next_page', self.rng.choice(['space', 'number 2', 'prev_page']))
        # 其余：不选，留着在途编码给后续动作

    # ---------- 动作 ----------

    def act_code(self) -> None:
        code = self.rng.choice(self.data.codes)
        if self.rng.random() < 0.4:
            code = code[:self.rng.randint(1, len(code))]
        self.keys(code)
        self.select()

    def act_letter(self) -> None:
        self.emit(f'key {self.rng.choice(WUBI_KEYS)}')

    def act_z(self) -> None:
        if self.profile.has_pinyin and self.rng.random() < 0.7:
            self.keys('z' + self.rng.choice(self.data.syllables))
        else:
            code = list(self.rng.choice(self.data.codes))
            for i in range(len(code)):
                if self.rng.random() < 0.4:
                    code[i] = 'z'
            self.keys(''.join(code))
        self.select()

    def act_pinyin(self) -> None:
        n = self.rng.choice([1, 1, 2])
        self.keys(''.join(self.rng.choice(self.data.syllables) for _ in range(n)))
        self.select()

    def act_phrase_drill(self) -> None:
        """自动造词演练：同一组单字逐字上屏两遍"""
        chars = [self.rng.choice(self.data.single_chars) for _ in range(self.rng.randint(2, 4))]
        for _ in range(2):
            for _, code in chars:
                self.keys(code)
                if len(code) < 4 or self.rng.random() < 0.3:
                    self.emit('space')
            if self.rng.random() < 0.3:
                self.emit(self.rng.choice(['break_auto_phrase', 'punct ,', 'escape']))

    def act_assoc(self) -> None:
        """联想演练：常用简码字上屏后接联想选择 / 翻页 / 其他键"""
        self.keys(self.rng.choice(self.data.short_codes))
        self.emit('space')
        for _ in range(self.rng.randint(0, 3)):
            self.emit(self.rng.choice(['number 1', 'number 2', 'number 3', 'number 7',
                                       'next_page', 'prev_page', 'escape', 'space',
                                       'semicolon', 'quote', 'backspace', 'punct ,']))

    def act_control(self) -> None:
        self.emit(self.rng.choice([
            'space', 'backspace', 'backspace', 'escape', 'enter', 'semicolon', 'quote',
            'next_page', 'prev_page', f'number {self.rng.randint(1, 9)}',
            f'number {self.rng.choice([0, 0, 10, 255])}',
        ]))

    def act_punct(self) -> None:
        pool = PUNCTS if self.rng.random() < 0.85 else OTHER_PUNCTS
        self.emit(f'punct {self.rng.choice(pool)}')

    def act_upper(self) -> None:
        self.emit(f'key {self.rng.choice("ABCDEFGHIJKLMNOPQRSTUVWXYZ")}')
        for _ in range(self.rng.randint(0, 4)):
            self.emit(f'key {self.rng.choice("abcxyz019")}')
        self.emit(self.rng.choice(['space', 'enter', 'backspace', 'escape', 'punct .']))

    def act_query(self) -> None:
        self.emit(self.rng.choice([
            'take_beep', 'take_beep', 'get_buffer', 'get_candidates', 'get_mode',
            'is_associating', 'has_pinyin', 'get_chinese_punct', 'get_full_width',
            'get_traditional',
            f'get_candidate_hint {self.rng.choice([0, 1, 2, 4, 5, 9, 10, 50])}',
        ]))

    def act_toggle(self) -> None:
        b = self.rng.randint(0, 1)
        self.emit(self.rng.choice([
            'toggle_chinese_punct', 'toggle_full_width', 'toggle_traditional',
            f'set_chinese_punct {b}', f'set_traditional {b}', f'set_code_hint {b}',
            f'set_common_chars_only {b}', f'set_association {b}', f'set_auto_phrase {b}',
        ]))

    def act_mode(self) -> None:
        self.emit('toggle_mode')
        for _ in range(self.rng.randint(0, 3)):
            self.emit(self.rng.choice(['key a', 'key Q', 'space', 'number 3', 'punct ,',
                                       'semicolon', 'quote', 'enter']))
        self.emit('toggle_mode')

    def act_custom(self) -> None:
        r = self.rng.random()
        if r < 0.3:
            self.emit(f'preview_word_code {self.random_word()}')
        elif r < 0.6:
            word = self.random_word()
            self.emit(f'add_custom_word {word}')
            self.custom.append(word)
        elif r < 0.8 and self.custom:
            word = self.rng.choice(self.custom)
            code = phrase_code(self.data, word) or 'aaaa'
            if self.rng.random() < 0.2:
                code = self.rng.choice(['-', 'aaaa', code[:-1] or '\\e'])
            self.emit(f'remove_custom_word {word} {code}')
        else:
            self.emit('list_custom_words')

    def act_user_dict(self) -> None:
        r = self.rng.random()
        if r < 0.3:
            code = ''.join(self.rng.choice(WUBI_KEYS) for _ in range(self.rng.randint(1, 4)))
            self.emit(f'add_user_word {code} {self.random_word()}')
        elif r < 0.6:
            self.emit(self.rng.choice(['save_user_dict', 'save_user_dict', 'save_user_dict @bad',
                                       'save_user_dict -']))
        else:
            self.emit('load_user_dict ' + self.rng.choice(
                ['@saved', '@saved', '@missing', '-'] + FIXTURES))

    def act_config(self) -> None:
        self.emit(random_config(self.rng, boundary=self.rng.random() < 0.15))

    def act_misc(self) -> None:
        self.emit(self.rng.choice(['break_auto_phrase', 'break_auto_phrase', 'reinit']))
        if self.lines[-1] == 'reinit':
            self.lines[-1] = self.lines[0]

    def build(self, steps: int) -> list[str]:
        self.emit(*self.profile.setup(self.rng, self))
        actions: dict[str, tuple[Callable[[], None], float]] = {
            'code': (self.act_code, 30), 'letter': (self.act_letter, 10),
            'z': (self.act_z, 4), 'pinyin': (self.act_pinyin, 2),
            'drill': (self.act_phrase_drill, 1), 'assoc': (self.act_assoc, 1),
            'control': (self.act_control, 12),
            'punct': (self.act_punct, 5), 'upper': (self.act_upper, 2),
            'query': (self.act_query, 8), 'toggle': (self.act_toggle, 1),
            'mode': (self.act_mode, 1), 'custom': (self.act_custom, 1.5),
            'user_dict': (self.act_user_dict, 1), 'config': (self.act_config, 0.3),
            'misc': (self.act_misc, 0.7),
        }
        names = list(actions)
        weights = [actions[n][1] * self.profile.weights.get(n, 1.0) for n in names]
        while len(self.lines) < steps:
            name = self.rng.choices(names, weights)[0]
            actions[name][0]()
        if self.rng.random() < 0.5:
            self.emit('save_user_dict')
        return self.lines


def random_config(rng: random.Random, boundary: bool = False) -> str:
    """set_config：多数取合法值，boundary 时含越界值"""
    b = [rng.randint(0, 1) for _ in range(3)]
    if boundary:
        enter = rng.choice([0, 1, 2, 3, 255])
        empty = rng.choice([0, 1, 2, 3, 255])
        count = rng.choice([0, 1, 10, 11, 255])
    else:
        enter = rng.choice([0, 0, 1, 2])
        empty = rng.choice([0, 0, 1, 2])
        count = rng.choice([3, 5, 5, 5, 7, 9, 10])
    return f'set_config {b[0]} {b[1]} {enter} {empty} {count} {b[2]}'


INIT_PY = f'init_pinyin {WUBI_PATH} {PINYIN_PATH}'
INIT_WUBI = f'init {WUBI_PATH}'
MIXED_OFF = 'set_config 1 1 0 0 5 0'


def custom_setup(rng: random.Random, gen: Gen) -> list[str]:
    lines = [INIT_PY, MIXED_OFF]
    for _ in range(rng.randint(4, 10)):
        word = gen.random_word()
        gen.custom.append(word)
        lines.append(f'add_custom_word {word}')
    lines.append('list_custom_words')
    return lines


def config_setup(rng: random.Random, _: Gen) -> list[str]:
    return [rng.choice([INIT_PY, INIT_WUBI]), random_config(rng, boundary=rng.random() < 0.35)]


def chaos_setup(rng: random.Random, _: Gen) -> list[str]:
    lines = [rng.choice([INIT_PY, INIT_WUBI]), random_config(rng)]
    for cmd in ['set_code_hint', 'set_common_chars_only', 'set_traditional',
                'set_chinese_punct', 'set_association', 'set_auto_phrase']:
        lines.append(f'{cmd} {rng.randint(0, 1)}')
    if rng.random() < 0.5:
        lines.append('toggle_full_width')
    lines.append('load_user_dict ' + rng.choice(FIXTURES[:2]))
    return lines


def fixed(*lines: str) -> Callable[[random.Random, Gen], list[str]]:
    return lambda _rng, _gen: list(lines)


PROFILES = [
    Profile('default', fixed(INIT_PY)),
    Profile('mixed_off', fixed(INIT_PY, MIXED_OFF)),
    Profile('code_hint_off', fixed(INIT_PY, MIXED_OFF, 'set_code_hint 0')),
    Profile('common_chars', fixed(INIT_PY, MIXED_OFF, 'set_common_chars_only 1'),
            {'z': 2.0}),
    Profile('traditional', fixed(INIT_PY, MIXED_OFF, 'set_traditional 1')),
    Profile('english_punct', fixed(INIT_PY, MIXED_OFF, 'set_chinese_punct 0'),
            {'punct': 3.0}),
    Profile('full_width', fixed(INIT_PY, MIXED_OFF, 'toggle_full_width'),
            {'punct': 2.0, 'upper': 2.0, 'mode': 2.0}),
    Profile('pinyin_mixed', fixed(INIT_PY, 'set_config 1 1 0 0 5 1'),
            {'pinyin': 8.0, 'z': 2.0}),
    Profile('association', fixed(INIT_PY, MIXED_OFF, 'set_association 1'),
            {'assoc': 12.0}),
    Profile('auto_phrase', fixed(INIT_PY, MIXED_OFF, 'set_auto_phrase 1'),
            {'drill': 12.0, 'custom': 2.0}),
    Profile('custom_words', custom_setup, {'custom': 4.0}),
    Profile('no_pinyin', fixed(INIT_WUBI), {'z': 2.0}, has_pinyin=False),
    Profile('config_variants', config_setup, {'config': 6.0}),
    Profile('mix_assoc_phrase_trad', fixed(
        INIT_PY, MIXED_OFF, 'set_association 1', 'set_auto_phrase 1',
        'set_traditional 1', 'set_common_chars_only 1'), {'drill': 6.0, 'assoc': 6.0}),
    Profile('mix_wubi_strict', fixed(
        INIT_WUBI, 'set_config 1 0 1 1 7 0', 'set_code_hint 0', 'toggle_full_width',
        'set_chinese_punct 0'), {'punct': 2.0, 'query': 1.5}, has_pinyin=False),
    Profile('chaos', chaos_setup, {'toggle': 10.0, 'config': 5.0, 'user_dict': 3.0,
                                   'mode': 3.0, 'misc': 3.0}),
]


def main() -> None:
    data = load_data()
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    for old in OUT_DIR.glob('*.txt'):
        old.unlink()
    total_scripts = total_steps = 0
    for pi, profile in enumerate(PROFILES):
        for i in range(SCRIPTS_PER_PROFILE):
            seed = 10_000 * (pi + 1) + i
            rng = random.Random(seed)
            gen = Gen(rng, data, profile)
            lines = gen.build(rng.randint(MIN_STEPS, MAX_STEPS))
            header = [f'# 随机对拍脚本：profile={profile.name} seed={seed}',
                      '# 由 scripts/gen_replay_scripts.py 生成，请勿手工编辑']
            path = OUT_DIR / f'r{pi:02d}_{profile.name}_{i:02d}.txt'
            path.write_text('\n'.join(header + lines) + '\n', encoding='utf-8', newline='\n')
            total_scripts += 1
            total_steps += len(lines)
    print(f'生成 {total_scripts} 条脚本，共 {total_steps} 步 → {OUT_DIR.relative_to(ROOT_DIR)}')


if __name__ == '__main__':
    main()
