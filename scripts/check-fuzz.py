#!/usr/bin/env python3
"""Every backend fuzz target runs fuzzed for a fixed budget.

[`docs/CI.md`](../docs/CI.md) § *Backend fuzz* states what this asserts. The roster is asked of
`go test -list` over every backend package rather than restated here, so a new `Fuzz*` function is
run with no edit to this file. Targets run in roster order and the run stops at the first failing
one, exiting with that run's status.

**Fail-closed on both ends.** A list command that exits non-zero, such as a test file that does not
compile, leaves the roster unmeasured; a roster of zero targets ran nothing. Each reports itself and
never prints a count.

What this has been run against, in both directions: cases/check-fuzz.md
"""

import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

PATTERN = "^Fuzz"
BUDGET = "10s"
TARGET = re.compile(PATTERN + r"\w*$")


def roster() -> list[tuple[str, str]]:
    """List every fuzz target in the order `go test -json -list` emits them.

    Returns:
        The `(package, name)` of each fuzz target.
    """
    listed = subprocess.run(
        ["go", "-C", "backend", "test", "-json", "-list", PATTERN, "./..."],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    if listed.returncode != 0:
        print(
            f"go test -list exited {listed.returncode}; the roster is unmeasured:\n{listed.stdout}{listed.stderr}",
            file=sys.stderr,
        )
        sys.exit(1)
    targets = []
    for line in listed.stdout.splitlines():
        event = json.loads(line)
        text = event.get("Output", "").strip()
        if event.get("Action") == "output" and TARGET.match(text):
            targets.append((event["Package"], text))
    return targets


def main() -> int:
    """Run each fuzz target for the fixed budget, stopping at the first failure.

    Returns:
        The process exit status: 0 when every target passed, otherwise the failing run's status.
    """
    targets = roster()
    if not targets:
        print("no fuzz target found; this ran nothing", file=sys.stderr)
        return 1
    for package, name in targets:
        run = subprocess.run(
            ["go", "-C", "backend", "test", package, "-run", "^$", "-fuzz", f"^{name}$", "-fuzztime", BUDGET],
            cwd=ROOT,
        )
        if run.returncode != 0:
            print(f"{package} {name} failed", file=sys.stderr)
            return run.returncode
    packages = len({package for package, _ in targets})
    print(f"{len(targets)} fuzz target(s) over {packages} package(s), {BUDGET} each")
    return 0


if __name__ == "__main__":
    sys.exit(main())
