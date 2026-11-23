"""Go 动态库（go/cabi）与 Rust 动态库在同一份 include/hangewubi.h 下的 ABI 一致性校验。

用法（从仓库根运行，仅 macOS）：
    python3 scripts/check_go_abi.py                     # a–e 全部检查
    python3 scripts/check_go_abi.py --no-rust           # 没有 cargo 时：只比 Go 动态库与 Go 引擎层回放器
    python3 scripts/check_go_abi.py --dylib <路径>      # 额外校验某个已构建的动态库（如 .app 包里的那个）
    python3 scripts/check_go_abi.py --bench             # 追加性能粗测（单步耗时 / 初始化耗时 / 常驻内存）

检查项：
    a 符号：头文件声明的每个函数都被导出，且不导出头文件之外的 ffi_ 符号
    b 布局：tests/abi/layout.c 与 go/cabi 的 TestLayout 打印的结构体 / 枚举布局逐字节一致
    c 对拍：tests/abi/replay_abi.c 经 dlopen 回放 tests/replay/**.txt，Rust / Go 动态库与引擎层回放器三方一致；
            ASan 构建的驱动对每个动态库再跑一遍；同一脚本循环 1 次与 50 次的常驻内存对比
    d FFI 层专项脚本 tests/replay/ffi/*.txt（随 c 一起回放）
    e panic 不越界：-tags hangewubi_testpanic 构建的动态库逐个入口注入 panic（tests/abi/panic_test.c）；
            正式构建不含该开关
"""

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from replay_compare import collect_scripts, count_steps, first_diff  # noqa: E402

ROOT_DIR = Path(__file__).resolve().parent.parent
HEADER = ROOT_DIR / 'include' / 'hangewubi.h'
ABI_DIR = ROOT_DIR / 'tests' / 'abi'
RUST_DYLIB = ROOT_DIR / 'target' / 'release' / 'libhangewubi.dylib'
RUST_REPLAY = ROOT_DIR / 'target' / 'release' / 'replay'
PANIC_ENV = 'HANGEWUBI_TEST_PANIC'
# 同一脚本循环 50 次相对 1 次的 malloc 在用量增长上限（KB）：超出视为随步数增长的泄漏。
# FFI 返回给宿主的字符串 / 候选列表都在 malloc 堆上；Go 运行时自身的线程等常驻分配约几十 KB 且不随步数增长。
# 常驻内存（phys_footprint）只作参考：Go 的 GC 允许堆长到约 2 倍存活量，循环多遍时会先涨后平。
MALLOC_GROWTH_LIMIT_KB = 256
CFLAGS = ['-std=c11', '-Wall', '-Wextra', '-Werror', f'-I{ROOT_DIR / "include"}']

results: list[tuple[str, bool, str]] = []


def report(name: str, ok: bool, detail: str) -> None:
    results.append((name, ok, detail))
    print(f'{"PASS" if ok else "FAIL"} {name}: {detail}', flush=True)


def run(cmd: list[str], **kw) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, cwd=ROOT_DIR, capture_output=True, **kw)


def must(cmd: list[str], env: dict[str, str] | None = None) -> None:
    print('$', ' '.join(cmd), flush=True)
    r = subprocess.run(cmd, cwd=ROOT_DIR, env=env)
    if r.returncode != 0:
        sys.exit(f'构建失败（退出码 {r.returncode}）: {" ".join(cmd)}')


def go_env() -> dict[str, str]:
    env = dict(os.environ, CGO_ENABLED='1', MACOSX_DEPLOYMENT_TARGET='14.0')
    env.setdefault('CGO_CFLAGS', '-O2 -mmacosx-version-min=14.0')
    env.setdefault('CGO_LDFLAGS', '-mmacosx-version-min=14.0')
    return env


def build(tmp: Path, with_rust: bool) -> dict[str, Path]:
    out = {
        'go_dylib': tmp / 'go' / 'libhangewubi.dylib',
        'panic_dylib': tmp / 'go-testpanic' / 'libhangewubi.dylib',
        'go_replay': tmp / 'replay-go',
        'driver': tmp / 'replay_abi',
        'driver_asan': tmp / 'replay_abi_asan',
        'layout': tmp / 'layout',
        'panic_test': tmp / 'panic_test',
    }
    go = ['go', '-C', str(ROOT_DIR / 'go'), 'build', '-trimpath']
    env = go_env()
    must(go + ['-buildmode=c-shared', '-o', str(out['go_dylib']), './cabi'], env)
    must(go + ['-tags', 'hangewubi_testpanic', '-buildmode=c-shared', '-o', str(out['panic_dylib']), './cabi'], env)
    must(go + ['-o', str(out['go_replay']), './cmd/replay'], env)
    must(['clang', *CFLAGS, '-O2', str(ABI_DIR / 'replay_abi.c'), '-o', str(out['driver'])])
    must(['clang', *CFLAGS, '-g', '-O1', '-fsanitize=address,undefined', '-fno-omit-frame-pointer',
          str(ABI_DIR / 'replay_abi.c'), '-o', str(out['driver_asan'])])
    must(['clang', *CFLAGS, str(ABI_DIR / 'layout.c'), '-o', str(out['layout'])])
    must(['clang', *CFLAGS, str(ABI_DIR / 'panic_test.c'), '-o', str(out['panic_test'])])
    if with_rust:
        must(['cargo', 'build', '--release'])
    return out


def header_functions() -> list[str]:
    return sorted(set(re.findall(r'\b(ffi_[a-z0-9_]+)\(', HEADER.read_text(encoding='utf-8'))))


def exported_ffi(dylib: Path) -> set[str]:
    r = run(['nm', '-gU', str(dylib)], text=True)
    names = (line.split()[-1] for line in r.stdout.splitlines() if line.strip())
    return {n.lstrip('_') for n in names if n.lstrip('_').startswith('ffi_')}


def check_symbols(dylibs: dict[str, Path]) -> None:
    want = set(header_functions())
    for label, dylib in dylibs.items():
        got = exported_ffi(dylib)
        missing, extra = sorted(want - got), sorted(got - want)
        ok = not missing and not extra
        detail = f'头文件 {len(want)} 个函数，导出 {len(got)} 个 ffi_ 符号'
        if missing:
            detail += f'；缺 {missing}'
        if extra:
            detail += f'；多 {extra}'
        report(f'a 符号 [{label}]', ok, detail)


def check_layout(layout_bin: Path, tmp: Path) -> None:
    c_out = run([str(layout_bin)]).stdout
    go_file = tmp / 'layout_go.txt'
    r = subprocess.run(['go', '-C', str(ROOT_DIR / 'go'), 'test', '-count=1', '-run', '^TestLayout$', './cabi'],
                       cwd=ROOT_DIR, env=dict(go_env(), HANGEWUBI_LAYOUT_OUT=str(go_file)), capture_output=True)
    go_out = go_file.read_bytes() if go_file.exists() else b''
    ok = r.returncode == 0 and c_out == go_out and c_out != b''
    report('b 布局', ok, f'{len(c_out.splitlines())} 行（sizeof / offsetof / 枚举值）'
           + ('一致' if ok else f' 不一致\n{first_diff(c_out, go_out, ("c", "go"))}'))


def replay_one(cmd: list[str], script: str) -> tuple[int, bytes, bytes]:
    r = run([*cmd, script])
    return r.returncode, r.stdout, r.stderr


def check_replay(label: str, refs: dict[str, list[str]], subjects: dict[str, list[str]],
                 scripts: list[str], jobs: int) -> None:
    """refs 的第一个是基准；其余 refs 与 subjects 都必须与基准逐字节一致"""
    ref_name = next(iter(refs))
    others = {**{k: v for k, v in refs.items() if k != ref_name}, **subjects}

    def one(script: str) -> str | None:
        code, base, err = replay_one(refs[ref_name], script)
        if code != 0:
            return f'{script}: {ref_name} 退出码 {code}: {err.decode("utf-8", "replace").strip()[:500]}'
        for name, cmd in others.items():
            c2, out, err2 = replay_one(cmd, script)
            if c2 != 0:
                return f'{script}: {name} 退出码 {c2}: {err2.decode("utf-8", "replace").strip()[:2000]}'
            if b'AddressSanitizer' in err2 or b'runtime error' in err2:
                return f'{script}: {name} 报告内存错误:\n{err2.decode("utf-8", "replace")[:2000]}'
            if out != base:
                return f'{script}: {name} 与 {ref_name} 不一致\n{first_diff(base, out, (ref_name, name))}'
        return None

    with ThreadPoolExecutor(max_workers=jobs) as pool:
        failures = [f for f in pool.map(one, scripts) if f]
    steps = sum(count_steps(s) for s in scripts)
    names = ' = '.join([ref_name, *others])
    detail = f'{len(scripts)} 条脚本 / {steps} 步，{names}'
    if failures:
        detail += f'；失败 {len(failures)} 条，首条:\n{failures[0]}'
    report(label, not failures, detail)


def bench_line(stderr: bytes) -> dict[str, int]:
    for line in stderr.decode('utf-8', 'replace').splitlines():
        if line.startswith('bench '):
            return {k: int(v) for k, v in (kv.split('=', 1) for kv in line.split()[1:]) if v.lstrip('-').isdigit()}
    return {}


def check_memory_growth(driver: Path, dylibs: dict[str, Path], script: str) -> None:
    for label, dylib in dylibs.items():
        once = bench_line(run([str(driver), '--bench', '--quiet', str(dylib), script]).stderr)
        many = bench_line(run([str(driver), '--bench', '--quiet', '--repeat', '50', str(dylib), script]).stderr)
        if not once or not many:
            report(f'c 内存增长 [{label}]', False, '驱动未输出 bench 行')
            continue
        growth = many['malloc_kb'] - once['malloc_kb']
        report(f'c 内存增长 [{label}]', growth < MALLOC_GROWTH_LIMIT_KB,
               f'{script} malloc 在用 ×1={once["malloc_kb"]}KB ×50={many["malloc_kb"]}KB 增长 {growth}KB'
               f'（上限 {MALLOC_GROWTH_LIMIT_KB}KB）；常驻 ×1={once["rss_kb"]}KB ×50={many["rss_kb"]}KB')


def check_panic(panic_test: Path, panic_dylib: Path, go_dylib: Path) -> None:
    failed = []
    funcs = header_functions()
    for fn in funcs:
        r = run([str(panic_test), str(panic_dylib), fn])
        if r.returncode != 0 or not r.stdout.startswith(b'PASS'):
            failed.append(f'{fn}（退出码 {r.returncode}）: {r.stderr.decode("utf-8", "replace").strip()[:300]}')
    leaked = PANIC_ENV.encode() in go_dylib.read_bytes()
    detail = f'{len(funcs) - len(failed)}/{len(funcs)} 个入口注入 panic 后返回安全默认值并可继续使用'
    detail += '；正式构建' + ('含有' if leaked else '不含') + f' {PANIC_ENV} 开关'
    if failed:
        detail += '\n    ' + '\n    '.join(failed[:5])
    report('e panic 不越界', not failed and not leaked, detail)


def bench(driver: Path, dylibs: dict[str, Path], script: str, rounds: int) -> None:
    print(f'\n性能粗测：{script}，每个动态库独立进程 × {rounds}')
    for label, dylib in dylibs.items():
        lines = [bench_line(run([str(driver), '--bench', '--quiet', str(dylib), script]).stderr)
                 for _ in range(rounds)]
        lines = [b for b in lines if b]
        if not lines:
            print(f'  {label}: 无 bench 输出')
            continue

        def med(key: str) -> int:
            vals = sorted(b[key] for b in lines)
            return vals[len(vals) // 2]

        print(f'  {label}: 单步中位 {med("median_ns") / 1000:.1f}µs  P99 {med("p99_ns") / 1000:.1f}µs  '
              f'最大 {max(b["max_ns"] for b in lines) / 1000:.1f}µs  快照中位 {med("snapshot_median_ns") / 1000:.1f}µs  '
              f'快照 P99 {med("snapshot_p99_ns") / 1000:.1f}µs  初始化 {med("init_ns") / 1e6:.1f}ms  '
              f'常驻 {med("rss_kb") / 1024:.1f}MB  峰值 {med("maxrss_kb") / 1024:.1f}MB')


def main() -> None:
    parser = argparse.ArgumentParser(description='Go / Rust 动态库 ABI 一致性校验')
    parser.add_argument('--no-rust', action='store_true', help='不构建 / 不比较 Rust 动态库（没有 cargo 时自动启用）')
    parser.add_argument('--dylib', action='append', default=[], type=Path, help='额外校验的动态库，可多次给出')
    parser.add_argument('-g', '--glob', action='append', default=[], help="相对 tests/replay 的 glob，如 'ffi/*'")
    parser.add_argument('--skip-asan', action='store_true', help='跳过 ASan 回放')
    parser.add_argument('--bench', action='store_true', help='追加性能粗测')
    parser.add_argument('--bench-rounds', type=int, default=5)
    parser.add_argument('-j', '--jobs', type=int, default=os.cpu_count() or 4)
    args = parser.parse_args()

    if sys.platform != 'darwin':
        sys.exit('check_go_abi.py 仅支持 macOS（动态库为 .dylib）')
    for tool in ('go', 'clang', 'nm'):
        if shutil.which(tool) is None:
            sys.exit(f'缺少 {tool}')
    with_rust = not args.no_rust and shutil.which('cargo') is not None
    if not with_rust:
        print('SKIP Rust 侧：' + ('--no-rust' if args.no_rust else '未找到 cargo') + '，只比较 Go 动态库与 Go 引擎层回放器')

    scripts = collect_scripts(args.glob)
    if not scripts:
        sys.exit('没有匹配的脚本')
    longest = max(scripts, key=count_steps)

    with tempfile.TemporaryDirectory(prefix='hangewubi-abi-') as tmp_str:
        tmp = Path(tmp_str)
        b = build(tmp, with_rust)
        dylibs = {'go': b['go_dylib']}
        if with_rust:
            dylibs['rust'] = RUST_DYLIB
        for i, extra in enumerate(args.dylib):
            dylibs[f'extra{i + 1}:{extra}'] = extra.resolve()

        print('')
        check_symbols(dylibs)
        check_layout(b['layout'], tmp)

        refs = {'rust-replay': [str(RUST_REPLAY)]} if with_rust else {}
        refs['go-replay'] = [str(b['go_replay'])]
        subjects = {f'abi[{k}]': [str(b['driver']), str(v)] for k, v in dylibs.items()}
        check_replay('c+d ABI 对拍', refs, subjects, scripts, args.jobs)
        if not args.skip_asan:
            asan = {f'asan[{k}]': [str(b['driver_asan']), str(v)] for k, v in dylibs.items()}
            os.environ.setdefault('ASAN_OPTIONS', 'detect_leaks=0:abort_on_error=0')
            check_replay('c ASan 回放', {next(iter(refs)): next(iter(refs.values()))}, asan, scripts, args.jobs)
        check_memory_growth(b['driver'], dylibs, longest)
        check_panic(b['panic_test'], b['panic_dylib'], b['go_dylib'])
        if args.bench:
            bench(b['driver'], dylibs, longest, args.bench_rounds)

    failed = [r for r in results if not r[1]]
    print('\n' + '=' * 60)
    print(f'ABI 校验：{len(results) - len(failed)} 项通过，{len(failed)} 项失败')
    for name, _, _ in failed:
        print(f'  FAIL {name}')
    sys.exit(1 if failed else 0)


if __name__ == '__main__':
    main()
