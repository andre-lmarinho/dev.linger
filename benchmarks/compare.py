#!/usr/bin/env python3

"""Paired benchmark comparison with hardware-independent indicators only.

Reports allocations, bytes per operation and release binary size for a base
and a candidate revision, and exits non-zero when the candidate does more
work. Elapsed time is deliberately excluded: it is machine-local and not a
DevLinger indicator.
"""

import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

PACKAGES = {
    "monitor": r"Benchmark(ControlledWorkload|Catalog)",
    "tray": r"^BenchmarkLayout$",
}
BENCHMARK = re.compile(
    r"^(Benchmark\S+?)(?:-\d+)?\s+\d+\s+"
    r"[\d.]+\s+ns/op\s+(\d+)\s+B/op\s+(\d+)\s+allocs/op$"
)
RELEASE_BINARY = ("Release binary", "bytes")
# How much each metric may grow, as a fraction. B/op varies with GC state.
TOLERANCE = {"B/op": 0.01, "allocs/op": 0, "bytes": 0}


def run(command, cwd, env=None):
    return subprocess.run(
        command, cwd=cwd, check=True, text=True, capture_output=True, env=env
    )


def fixture_sources(root):
    return {
        path.relative_to(root).as_posix()
        for package in PACKAGES
        for path in (root / "internal" / package).glob("*perf_test.go")
    }


def verify_same_fixture(before, after):
    sources = fixture_sources(before) | fixture_sources(after)
    if not sources:
        raise SystemExit("benchmark comparison found no *perf_test.go fixtures")
    different = [
        path
        for path in sorted(sources)
        if not (before / path).is_file()
        or not (after / path).is_file()
        or (before / path).read_bytes() != (after / path).read_bytes()
    ]
    if different:
        raise SystemExit(
            "benchmark comparison requires identical fixtures:\n- "
            + "\n- ".join(different)
        )


def parse(output):
    result = {}
    for line in output.splitlines():
        match = BENCHMARK.match(line)
        if match:
            name = match.group(1).removeprefix("Benchmark")
            result[name, "B/op"] = int(match.group(2))
            result[name, "allocs/op"] = int(match.group(3))
    return result


def delta(before, after):
    if before == 0:
        return "—"
    return f"{(after - before) / before:+.1%}"


def main():
    if len(sys.argv) != 3:
        raise SystemExit(f"usage: {sys.argv[0]} BASE_WORKTREE CANDIDATE_WORKTREE")

    roots = {
        "base": Path(sys.argv[1]).resolve(),
        "candidate": Path(sys.argv[2]).resolve(),
    }
    verify_same_fixture(roots["base"], roots["candidate"])

    # Pin one toolchain for both revisions: independent per-directory
    # selection could otherwise compare binaries built by different Go
    # versions.
    selected = run(["go", "env", "GOVERSION"], Path.cwd()).stdout.strip()
    env = {**os.environ, "GOTOOLCHAIN": selected}
    print(f"toolchain: {selected}")

    def build(command, version, root):
        try:
            run(command, root, env)
        except subprocess.CalledProcessError as error:
            raise SystemExit(
                f"{version}: cannot build with the selected toolchain {selected}:\n"
                f"{(error.stderr or '').strip()}"
            ) from error

    with tempfile.TemporaryDirectory(prefix="devlinger-benchmark-") as tmp:
        tmp = Path(tmp)
        measurements = {}
        for version, root in roots.items():
            combined = {}
            for package, pattern in PACKAGES.items():
                binary = tmp / f"{version}-{package}.test"
                build(
                    ["go", "test", "-c", "-o", str(binary), f"./internal/{package}"],
                    version,
                    root,
                )
                output = run([
                    str(binary),
                    "-test.run", "^$",
                    "-test.bench", pattern,
                    "-test.benchmem",
                    "-test.benchtime", "1s",
                ], root).stdout
                parsed = parse(output)
                if not parsed:
                    raise SystemExit(f"{version}: no benchmarks matched {pattern!r}")
                combined.update(parsed)

            release = tmp / f"{version}-release"
            build(["scripts/build-binary.sh", str(release)], version, root)
            combined[RELEASE_BINARY] = release.stat().st_size
            measurements[version] = combined

    base, candidate = measurements["base"], measurements["candidate"]
    if base.keys() != candidate.keys():
        raise SystemExit("base and candidate produced different benchmark names")

    regressions = []
    print("| Benchmark | Metric | Base | Candidate | Change | Verdict |")
    print("|---|---:|---:|---:|---:|---|")
    for (name, metric), before in sorted(base.items()):
        after = candidate[name, metric]
        verdict = "OK"
        if after > before * (1 + TOLERANCE[metric]):
            verdict = "REGRESSION"
            regressions.append(f"{name} {metric}: {before} -> {after}")
        print(
            f"| {name} | {metric} | {before} | {after} | "
            f"{delta(before, after)} | {verdict} |"
        )

    if regressions:
        print("\nRegressions:", "; ".join(regressions), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
