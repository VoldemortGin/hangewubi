"""生成 GB2312 一二级汉字表（6763 字），供 Go 包嵌入。

用法（从仓库根运行）：python3 scripts/gen_gb2312_table.py
输出：go/hangewubi/gb2312_hanzi.txt（UTF-8，按码点升序，每行最多 50 字）。
"""

from pathlib import Path

ROOT_DIR = Path(__file__).resolve().parent.parent
OUTPUT = ROOT_DIR / 'go' / 'hangewubi' / 'gb2312_hanzi.txt'
EXPECTED_COUNT = 6763
CHARS_PER_LINE = 50


def collect_hanzi() -> list[str]:
    chars: set[str] = set()
    for b1 in range(0xB0, 0xF8):
        for b2 in range(0xA1, 0xFF):
            try:
                chars.add(bytes((b1, b2)).decode('gb2312'))
            except UnicodeDecodeError:
                continue
    return sorted(chars)


def main() -> None:
    hanzi = collect_hanzi()
    assert len(hanzi) == EXPECTED_COUNT, len(hanzi)
    lines = [
        ''.join(hanzi[i:i + CHARS_PER_LINE])
        for i in range(0, len(hanzi), CHARS_PER_LINE)
    ]
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    with OUTPUT.open('w', encoding='utf-8', newline='\n') as f:
        f.write('\n'.join(lines) + '\n')
    print(f'wrote {len(hanzi)} chars, {len(lines)} lines -> {OUTPUT}')


if __name__ == '__main__':
    main()
