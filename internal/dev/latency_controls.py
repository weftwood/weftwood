"""Build instrumented CLI variants for TestDevEditLatency on Unix."""

import argparse
import json
from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[2]
BASE = "40f6b06"
PRE_WATCH = "3e1be70"
VARIANTS = ("main", "watch-paused", "settle-off", "pre-watch", "fixed")


def git_source(revision, path):
    return subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=ROOT, text=True)


def replace_once(source, old, new):
    if source.count(old) != 1:
        raise ValueError(f"expected one match for {old!r}")
    return source.replace(old, new, 1)


def build_variant(out, variant):
    overlay = {}

    def write_overlay(name, source):
        path = out / f"{variant}-{Path(name).name}"
        path.write_text(source)
        overlay[str(ROOT / name)] = str(path)

    run = "internal/dev/run.go"
    if variant == "fixed":
        source = (ROOT / run).read_text()
    else:
        source = git_source(PRE_WATCH if variant == "pre-watch" else BASE, run)
        watch = "internal/dev/watch.go"
        write_overlay(watch, git_source(BASE, watch))

    source = replace_once(source,
        'p.log.Printf("weft dev: go build #%d", p.builds)',
        '''p.log.Printf("weft dev: go build #%d", p.builds)
        traceBuild := p.builds
        p.log.Printf("trace build-start %d %d", traceBuild, time.Now().UnixNano())''')
    source = replace_once(source, "go func() { done <- cmd.Wait() }()", '''go func() {
        err := cmd.Wait()
        p.log.Printf("trace build-end %d %d", traceBuild, time.Now().UnixNano())
        done <- err
    }()''')
    source = replace_once(source, "next, err := p.pool.start(cmd, addr, manifest)", '''
    p.log.Printf("trace launch-start %d %d", p.builds, time.Now().UnixNano())
    next, err := p.pool.start(cmd, addr, manifest)
    p.log.Printf("trace launch-end %d %d", p.builds, time.Now().UnixNano())''')
    source = replace_once(source, 'p.log.Printf("weft dev: app ready")', '''
    p.log.Printf("weft dev: app ready")
    p.log.Printf("trace ready %d %d", p.builds, time.Now().UnixNano())''')

    if variant == "settle-off":
        source = replace_once(source, "if !refresh && p.config.HasTailwind() {",
                              "if false && !refresh && p.config.HasTailwind() {")
    if variant != "pre-watch":
        source = replace_once(source, "go func() { stale <- check() }()", '''go func() {
            p.log.Printf("trace check-start 0 %d", time.Now().UnixNano())
            result := check()
            p.log.Printf("trace check-end 0 %d", time.Now().UnixNano())
            stale <- result
        }()''')

        watcher = "internal/appbuild/tailwind_watch.go"
        tailwind = git_source(BASE, watcher)
        tailwind = replace_once(tailwind, 'if strings.HasPrefix(line, "Done in ") {',
            r'''if strings.HasPrefix(line, "Done in ") {
            fmt.Fprintf(os.Stderr, "trace watch-done 0 %d %s\n", time.Now().UnixNano(), line)''')
        if variant == "watch-paused":
            tailwind = replace_once(tailwind, '"sync/atomic"', '"sync/atomic"\n"syscall"')
            tailwind = replace_once(tailwind, "if result.err == nil {\n\t\t\t\treturn", '''
            if result.err == nil {
                if err := syscall.Kill(cmd.Process.Pid, syscall.SIGSTOP); err != nil {
                    panic(err)
                }
                return''')
        write_overlay(watcher, tailwind)

    write_overlay(run, source)
    config = out / f"{variant}.json"
    config.write_text(json.dumps({"Replace": overlay}))
    subprocess.run(["go", "build", "-overlay", str(config), "-o", str(out / variant), "./cmd/weft"],
                   cwd=ROOT, check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("out", type=Path)
    parser.add_argument("variants", metavar="variant", nargs="*")
    args = parser.parse_args()
    out = args.out.resolve()
    out.mkdir(parents=True, exist_ok=True)
    for variant in args.variants or VARIANTS:
        if variant not in VARIANTS:
            parser.error(f"unknown variant {variant!r}, choose from {', '.join(VARIANTS)}")
        build_variant(out, variant)
