"""Rust 核心与 Go 移植版的确定性对拍。

用法（从仓库根运行）：
    python3 scripts/replay_compare.py                  # 构建两侧回放器，逐脚本逐字节比对
    python3 scripts/replay_compare.py --rust-only      # 只跑 Rust，检查无崩溃
    python3 scripts/replay_compare.py --determinism    # Rust 每个脚本跑两次，检查输出一致
    python3 scripts/replay_compare.py -g 'manual/*' -g 'random/r08_*'

脚本位于 tests/replay/**.txt，格式见 src/bin/replay.rs 顶部规范。
回放器以仓库根为工作目录、以相对仓库根的脚本路径为唯一参数运行。
"""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path

ROOT_DIR = Path(__file__).resolve().parent.parent
SCRIPTS_DIR = ROOT_DIR / 'tests' / 'replay'
GO_DIR = ROOT_DIR / 'go'
EXE = '.exe' if os.name == 'nt' else ''
RUST_BIN = ROOT_DIR / 'target' / 'release' / f'replay{EXE}'
CONTEXT = 3


@dataclass
class Outcome:
    script: str
    steps: int
    ok: bool
    message: str = ''


def run(cmd: list[str], cwd: Path) -> None:
    print('$', ' '.join(cmd), flush=True)
    result = subprocess.run(cmd, cwd=cwd)
    if result.returncode != 0:
        sys.exit(f'构建失败（退出码 {result.returncode}）: {" ".join(cmd)}')


def build_rust() -> Path:
    run(['cargo', 'build', '--release', '--bin', 'replay'], ROOT_DIR)
    return RUST_BIN


def build_go(out_dir: Path) -> Path:
    if shutil.which('go') is None:
        sys.exit('未找到 go 命令：请安装 Go，或用 --rust-only 只跑 Rust 侧。')
    if not (GO_DIR / 'cmd' / 'replay').is_dir():
        sys.exit('Go 回放器 go/cmd/replay 尚不存在：待 Go 侧实现后再对拍，'
                 '或用 --rust-only 只跑 Rust 侧。')
    out = out_dir / f'replay{EXE}'
    run(['go', 'build', '-o', str(out), './cmd/replay'], GO_DIR)
    return out


def collect_scripts(globs: list[str]) -> list[str]:
    patterns = globs or ['**/*.txt']
    found: set[Path] = set()
    for pattern in patterns:
        found.update(p for p in SCRIPTS_DIR.glob(pattern) if p.is_file() and p.suffix == '.txt')
    return sorted(p.relative_to(ROOT_DIR).as_posix() for p in found)


def count_steps(script: str) -> int:
    text = (ROOT_DIR / script).read_text(encoding='utf-8')
    lines = (line.strip(' \t\r') for line in text.split('\n'))
    return sum(1 for line in lines if line and not line.startswith('#'))


def replay(binary: Path, script: str) -> tuple[int, bytes, bytes]:
    result = subprocess.run([str(binary), script], cwd=ROOT_DIR, capture_output=True)
    return result.returncode, result.stdout, result.stderr


def first_diff(left: bytes, right: bytes, names: tuple[str, str]) -> str:
    a = left.decode('utf-8', 'replace').split('\n')
    b = right.decode('utf-8', 'replace').split('\n')
    i = next((k for k, (x, y) in enumerate(zip(a, b)) if x != y), min(len(a), len(b)))
    lo = max(0, i - CONTEXT)
    out = [f'    首处差异在输出第 {i + 1} 行（上下文 {CONTEXT} 行）：']
    for name, lines in zip(names, (a, b)):
        out.append(f'    --- {name}')
        for k in range(lo, min(len(lines), i + CONTEXT + 1)):
            mark = '>' if k == i else ' '
            out.append(f'    {mark}{k + 1:6d} | {lines[k]}')
    return '\n'.join(out)


def check_one(script: str, rust: Path, other: Path | None, label: str) -> Outcome:
    steps = count_steps(script)
    code, out, err = replay(rust, script)
    if code != 0:
        return Outcome(script, steps, False,
                       f'    Rust 回放器退出码 {code}: {err.decode("utf-8", "replace").strip()}')
    if other is None:
        return Outcome(script, steps, True)
    code2, out2, err2 = replay(other, script)
    if code2 != 0:
        return Outcome(script, steps, False,
                       f'    {label} 退出码 {code2}: {err2.decode("utf-8", "replace").strip()}')
    if out != out2:
        return Outcome(script, steps, False, first_diff(out, out2, ('rust', label)))
    return Outcome(script, steps, True)


def main() -> None:
    parser = argparse.ArgumentParser(description='Rust / Go 回放器确定性对拍')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--rust-only', action='store_true', help='只跑 Rust，检查无崩溃')
    mode.add_argument('--determinism', action='store_true',
                      help='Rust 每个脚本跑两次，检查输出逐字节一致')
    parser.add_argument('-g', '--glob', action='append', default=[],
                        help="相对 tests/replay 的 glob，可多次给出，如 'manual/*'")
    parser.add_argument('-j', '--jobs', type=int, default=os.cpu_count() or 4, help='并发数')
    args = parser.parse_args()

    scripts = collect_scripts(args.glob)
    if not scripts:
        sys.exit('没有匹配的脚本')
    rust = build_rust()
    with tempfile.TemporaryDirectory(prefix='hangewubi-replay-go-') as tmp:
        if args.rust_only:
            other, label = None, ''
        elif args.determinism:
            other, label = rust, 'rust(第 2 次)'
        else:
            other, label = build_go(Path(tmp)), 'go'
        with ThreadPoolExecutor(max_workers=max(1, args.jobs)) as pool:
            outcomes = list(pool.map(lambda s: check_one(s, rust, other, label), scripts))

    failed = [o for o in outcomes if not o.ok]
    for o in failed:
        print(f'FAIL {o.script}\n{o.message}')
    total_steps = sum(o.steps for o in outcomes)
    print(f'脚本 {len(outcomes)} 条，总步数 {total_steps}，'
          f'通过 {len(outcomes) - len(failed)}，失败 {len(failed)}')
    sys.exit(1 if failed else 0)


if __name__ == '__main__':
    main()
