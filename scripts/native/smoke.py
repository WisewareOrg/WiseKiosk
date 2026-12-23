#!/usr/bin/env python3
"""The application comes up and serves natively on the architecture it was built for.

SRS019<!-- The backend runs on every supported architecture --> is settled for the architecture
no published image carries, over a binary and the bundle it is pointed at.

- The ELF header's machine field and the recorded `GOARM` are read against what the caller asked
  for, before anything is started.
- A held address is refused before anything is probed.
- The binary is started with the bundle as its static root and asked for liveness to a bound.
- The page's own path is fetched.

The ARMv6 half is what the toolchain recorded about the build, not a property of the instructions
emitted. Reading it needs `go` on PATH, whose absence fails this rather than skipping the assertion.

Why each is asserted and what the emulation does not settle is docs/CI.md § Native binary run;
what this has been run against is ../cases/smoke-native.md.

Usage: smoke.py <binary> <static-root> <goarch>[/<goarm>]
"""

import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from typing import IO

# The address the binary compiles in; not a flag (ADR 0020 rev 7).
HOST = "127.0.0.1"
PORT = 8080
ADDRESS = f"{HOST}:{PORT}"

HEALTH_URL = "/healthz"
PAGE_URL = "/"

# How long the process is given to answer, and how often it is asked.
READY_TIMEOUT = 30.0
READY_INTERVAL = 0.2

# How long the process is given to leave after it is asked to, before it is taken down harder.
STOP_TIMEOUT = 5.0

# An ELF header's machine field, spelled as the Go build environment spells it.
ELF_MACHINES = {0x03: "386", 0x28: "arm", 0x3E: "amd64", 0xB7: "arm64"}

# The build setting carrying the ARM revision, and the one architecture that records it.
REVISION_SETTING = "GOARM"
REVISION_ARCH = "arm"

ELF_MAGIC = b"\x7fELF"


def fail(problems: list[str]) -> int:
    """Print the problems found to stderr.

    Args:
        problems: The problem descriptions.

    Returns:
        The process exit status for a failed run.
    """
    print(f"{len(problems)} problem(s):", file=sys.stderr)
    for problem in problems:
        print(f"  {problem}", file=sys.stderr)
    return 1


class RunError(Exception):
    """A binary that could not be read, or could not be run."""


def machine(binary: str) -> tuple[str, str]:
    """Read the width and architecture the binary's own ELF header declares.

    Args:
        binary: The path to the binary.

    Returns:
        The ELF class and the architecture in the Go build environment's spelling.

    Raises:
        RunError: If the file cannot be read or is not an ELF binary.
    """
    try:
        with open(binary, "rb") as handle:
            header = handle.read(20)
    except OSError as error:
        raise RunError(f"{binary} could not be read ({error})") from error
    if len(header) < 20 or header[:4] != ELF_MAGIC:
        raise RunError(f"{binary} is not an ELF binary")
    width = {1: "elf32", 2: "elf64"}.get(header[4], f"class {header[4]}")
    order = "<" if header[5] == 1 else ">"
    declared = struct.unpack_from(f"{order}H", header, 18)[0]
    return width, ELF_MACHINES.get(declared, hex(declared))


def build_setting(binary: str, name: str) -> str:
    """Read a setting the Go toolchain recorded in the binary.

    Args:
        binary: The path to the binary.
        name: The build setting's name.

    Returns:
        The setting's value.

    Raises:
        RunError: If `go` cannot be run, exits non-zero, or the binary records no such setting.
    """
    try:
        finished = subprocess.run(["go", "version", "-m", binary], capture_output=True)
    except OSError as error:
        raise RunError(f"go could not be run to read {binary}'s build settings ({error})") from error
    if finished.returncode != 0:
        detail = finished.stderr.decode(errors="replace").strip().split("\n")[-1]
        raise RunError(f"`go version -m {binary}` exited {finished.returncode} ({detail})")
    for line in finished.stdout.decode(errors="replace").splitlines():
        fields = line.split()
        if len(fields) == 2 and fields[0] == "build" and fields[1].startswith(f"{name}="):
            return fields[1].split("=", 1)[1]
    raise RunError(f"{binary} records no {name} among its build settings")


def check_architecture(binary: str, observed: str, expected: str, problems: list[str]) -> None:
    """Check the binary is a build for the architecture, and revision, the caller asked for.

    `expected` is the build environment's spelling, `arm/6` or `amd64`: an architecture, carrying a
    revision where that architecture records one and not otherwise.

    Args:
        binary: The path to the binary.
        observed: The architecture the ELF header declares.
        expected: The architecture, with its revision where one applies, the caller asked for.
        problems: The list a mismatch is appended to.
    """
    goarch, separator, goarm = expected.partition("/")
    if goarch == REVISION_ARCH and not goarm:
        problems.append(
            f"{expected} names no {REVISION_SETTING} — an {REVISION_ARCH} build records one, so this "
            f"would accept any revision"
        )
        return
    if goarch != REVISION_ARCH and separator:
        problems.append(
            f"{expected} names a {REVISION_SETTING} — only an {REVISION_ARCH} build records one, so "
            f"no binary satisfies this"
        )
        return
    if observed != goarch:
        problems.append(
            f"{binary} is an {observed} build and this asked for {goarch} — the ELF header's machine "
            f"is not the architecture the binary was to be built for"
        )
        return
    if not goarm:
        return
    recorded = build_setting(binary, REVISION_SETTING)
    if recorded != goarm:
        problems.append(
            f"{binary} records {REVISION_SETTING}={recorded} and this asked for {goarm} — the header "
            f"reaches {observed} and no further, so the recorded setting is what carries the revision"
        )


def address_held() -> bool:
    """Report whether something is already listening where the binary is about to bind.

    Returns:
        True when a connection to the address succeeds.
    """
    with socket.socket() as probe:
        probe.settimeout(1)
        return probe.connect_ex((HOST, PORT)) == 0


def start(binary: str, root: str, output: IO[bytes]) -> subprocess.Popen[bytes]:
    """Start the binary serving a directory as the bundle, its output collected in a file.

    Args:
        binary: The path to the binary.
        root: The static root the binary serves.
        output: The file the process's stdout and stderr are written to.

    Returns:
        The running process.

    Raises:
        RunError: If the binary cannot be run.
    """
    try:
        return subprocess.Popen([binary, "-static-root", root], stdout=output, stderr=output)
    except OSError as error:
        raise RunError(f"{binary} could not be run ({error})") from error


def said(output: IO[bytes]) -> str:
    """Read whatever the process wrote before it stopped, as one line.

    Args:
        output: The file the process's output was collected in.

    Returns:
        The output with whitespace collapsed, or a note that it said nothing.
    """
    output.seek(0)
    return " ".join(output.read().decode(errors="replace").split()) or "and said nothing"


def fetch(path: str) -> int:
    """GET a path on the binary's address and return the status, with an HTTP error reported as a status.

    Args:
        path: The URL path.

    Returns:
        The status code.
    """
    try:
        with urllib.request.urlopen(f"http://{ADDRESS}{path}", timeout=5) as response:
            return response.status
    except urllib.error.HTTPError as error:
        return error.code


def wait_ready(process: subprocess.Popen[bytes], output: IO[bytes], problems: list[str]) -> bool:
    """Poll liveness until the process answers, or report that it never did.

    Args:
        process: The running binary.
        output: The file the process's output is collected in.
        problems: The list an early exit or a failure to answer is appended to.

    Returns:
        True once the process answers 200, False when it exits or the timeout passes.
    """
    deadline = time.monotonic() + READY_TIMEOUT
    while time.monotonic() < deadline:
        if process.poll() is not None:
            problems.append(
                f"the process exited {process.returncode} before answering {HEALTH_URL} — nothing "
                f"this binary was built for came up serving ({said(output)})"
            )
            return False
        try:
            status = fetch(HEALTH_URL)
        except OSError:
            time.sleep(READY_INTERVAL)
            continue
        if status == 200:
            return True
        time.sleep(READY_INTERVAL)
    problems.append(
        f"no 200 from {HEALTH_URL} within {READY_TIMEOUT:.0f}s — nothing this binary was built for came up serving"
    )
    return False


def check_page(root: str, problems: list[str]) -> None:
    """Check the served tree answers for the page.

    Args:
        root: The static root being served.
        problems: The list a failed assertion is appended to.
    """
    try:
        status = fetch(PAGE_URL)
    except OSError as error:
        problems.append(f"{PAGE_URL} could not be reached ({error}) though {HEALTH_URL} answered")
        return
    if status != 200:
        problems.append(
            f"{PAGE_URL} answered {status}, expected 200 — the process is serving, and what it was "
            f"pointed at ({root}) is not a bundle it can serve"
        )


def stop(process: subprocess.Popen[bytes]) -> None:
    """Ask the process to leave, and take it down harder if it does not.

    Args:
        process: The running binary.
    """
    process.terminate()
    try:
        process.wait(timeout=STOP_TIMEOUT)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


def check_serving(binary: str, root: str, problems: list[str]) -> None:
    """Check the binary answers on its port and serves the bundle.

    Args:
        binary: The path to the binary.
        root: The static root the binary serves.
        problems: The list a failed assertion is appended to.
    """
    with tempfile.TemporaryFile() as output:
        process = start(binary, root, output)
        try:
            if not wait_ready(process, output, problems):
                return
            check_page(root, problems)
        finally:
            stop(process)


def main() -> int:
    """Assert the binary is built for the requested architecture, comes up, and serves the bundle.

    Returns:
        The process exit status.
    """
    if len(sys.argv) != 4:
        print(__doc__.strip().split("\n")[-1], file=sys.stderr)
        return 2
    binary, root, expected = sys.argv[1:4]

    problems = []
    try:
        width, observed = machine(binary)
        # Asserted before anything is started.
        check_architecture(binary, observed, expected, problems)
        if problems:
            return fail(problems)
        if address_held():
            return fail(
                [
                    f"something is already listening on {ADDRESS}, the address {binary} compiles in — "
                    f"every question below would have been answered by that process — this judged no binary"
                ]
            )
        check_serving(binary, root, problems)
    except RunError as error:
        return fail([f"{error} — this judged no binary"])

    if problems:
        return fail(problems)
    print(f"{binary} ({width}, built for {expected}) came up serving {root}, answered {HEALTH_URL} and {PAGE_URL}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
