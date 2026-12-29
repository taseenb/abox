#!/usr/bin/env python3
"""mutate.py go FILE OLD NEW PKG [PATTERN]        the tests of a Go package (from cli/)
mutate.py ts FILE OLD NEW TESTFILE [PATTERN]   one runner test file (from runner/)
mutate.py sh FILE OLD NEW NAME COMMAND         COMMAND in the Linux gate container, logged as mut-NAME

One planted fault: FILE (relative to the repository) with OLD, which it must hold exactly once, replaced by NEW. Prints
KILLED (the tests failed: the fault is caught, exit 0) or SURVIVED (they passed: a gap, exit 1). `go` never touches the
tree (go test -overlay); `ts` and `sh` change the file in place, keep a copy in tmp/mutate/ and always put it back.
\\n and \\t in OLD and NEW are expanded.
"""
import json
import os
import shutil
import subprocess
import sys

REPO = os.path.realpath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
SCRATCH = os.path.join(REPO, "tmp", "mutate")


def run(cmd: list[str], cwd: str, env: dict[str, str] | None = None, timeout: int | None = None) -> bool:
    """Whether cmd passed; one past its timeout is killed with what it started, and has failed."""
    proc = subprocess.Popen(cmd, cwd=os.path.join(REPO, cwd), env=env, start_new_session=True)
    try:
        return proc.wait(timeout=timeout) == 0
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, 9)
        proc.wait()
        return False


def in_place(path: str, text: str, mutated: str, test) -> bool:
    backup = os.path.join(SCRATCH, os.path.basename(path) + ".orig")
    shutil.copyfile(path, backup)
    try:
        with open(path, "w", encoding="utf-8") as f:
            f.write(mutated)
        return test()
    finally:
        shutil.copyfile(backup, path)
        with open(path, encoding="utf-8") as f:
            if f.read() != text:
                sys.exit(f"RESTORE FAILED for {path}: the original is {backup}")


def main() -> int:
    args = sys.argv[1:]
    if not args or args[0] not in ("go", "ts", "sh") or len(args) not in ((6,) if args[0] == "sh" else (5, 6)):
        print(__doc__)
        return 2
    kind, file, old, new, target = args[:5]
    last = args[5] if len(args) == 6 else ""
    old, new = (s.replace("\\n", "\n").replace("\\t", "\t") for s in (old, new))
    path = os.path.join(REPO, file)
    with open(path, encoding="utf-8") as f:
        text = f.read()
    if text.count(old) != 1:
        print(f"OLD occurs {text.count(old)} times in {file}; it must occur exactly once")
        return 2
    mutated = text.replace(old, new)
    os.makedirs(SCRATCH, exist_ok=True)
    if kind == "go":
        copy, overlay = os.path.join(SCRATCH, os.path.basename(path)), os.path.join(SCRATCH, "overlay.json")
        with open(copy, "w", encoding="utf-8") as f:
            f.write(mutated)
        with open(overlay, "w", encoding="utf-8") as f:
            json.dump({"Replace": {path: copy}}, f)
        cmd = ["go", "test", "-tags", "aboxtesthooks", "-overlay", overlay, "-count=1", *(["-run", last] if last else []), target]
        passed = run(cmd, "cli")
    elif kind == "ts":
        cmd = ["npx", "tsx", "--test", "--test-force-exit", "--test-timeout=120000", "--import", "./test/isolate-host.ts",
               *(["--test-name-pattern", last] if last else []), target]
        passed = in_place(path, text, mutated, lambda: run(cmd, "runner", timeout=300))
    else:
        cmd = [os.path.join(REPO, "scripts", "dev", "linux-gate", "gate.sh"), "mut-" + target, last]
        passed = in_place(path, text, mutated, lambda: run(cmd, ".", env={**os.environ, "SRC_MODE": "tree"}))
    print(f"{'SURVIVED' if passed else 'KILLED'}  {file}: {old[:70]!r}")
    return 1 if passed else 0


if __name__ == "__main__":
    sys.exit(main())
