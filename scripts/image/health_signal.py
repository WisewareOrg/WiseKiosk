#!/usr/bin/env python3
"""The image's health signal is healthy while the backend serves and unhealthy while it does not.

docs/CI.md § Deployment and bring-up: a signal only ever observed in the healthy state cannot be
told from a hardcoded success. Both states are read from one command — the argument vector the
image's own `HEALTHCHECK` declares, rather than a command restated here, so what is asserted is the
signal a container runtime reports on.

- **Serving.** The declared vector, run inside a container that answers liveness, exits 0.
- **Not serving.** The same vector, run in a container of its own where nothing is listening, exits
  non-zero. A container's health is judged from inside its own network namespace, which is what
  makes the second direction a container rather than a stopped server.

Docker reserves 125, 126 and 127 for a container that never ran the command; the second direction
treats those as having judged nothing, so a vector that cannot be executed does not read as a
correctly reported failure.

Usage: health_signal.py [image-ref]
"""

import json
import subprocess
import sys
import time
import urllib.error
import urllib.request

DEFAULT_IMAGE = "wisekiosk:citest"

HEALTH_URL = "/healthz"

READY_TIMEOUT = 30.0
READY_INTERVAL = 0.2

# The declared form this can run both inside a running container and as a container's entrypoint.
# A shell-form declaration is one string rather than a vector, and is reported rather than run.
HEALTHCHECK_FORM = "CMD"

# What docker returns when the container did not run the command it was given.
DOCKER_RESERVED = {125, 126, 127}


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


class DockerError(Exception):
    """A docker command that did not run, or did not succeed."""


def run(*arguments: str) -> tuple[int, str, str]:
    """Run a docker command and return its outcome, whatever the status.

    Args:
        *arguments: The arguments following `docker`.

    Returns:
        The exit status, the last line of stderr, and the decoded stdout.

    Raises:
        DockerError: If docker cannot be run.
    """
    try:
        finished = subprocess.run(["docker", *arguments], capture_output=True)
    except OSError as error:
        raise DockerError(f"docker could not be run ({error})") from error
    detail = finished.stderr.decode(errors="replace").strip().split("\n")[-1]
    return finished.returncode, detail, finished.stdout.decode(errors="replace")


def docker(*arguments: str) -> str:
    """Run a docker command and return its stdout.

    Args:
        *arguments: The arguments following `docker`.

    Returns:
        The decoded standard output.

    Raises:
        DockerError: If docker cannot be run or exits non-zero.
    """
    status, detail, stdout = run(*arguments)
    if status != 0:
        raise DockerError(f"`docker {' '.join(arguments)}` exited {status} ({detail})")
    return stdout


def declared(image: str, problems: list[str]) -> list[str] | None:
    """Return the argument vector the image's own HEALTHCHECK runs.

    Args:
        image: The image reference to inspect.
        problems: The list a missing `CMD`-form healthcheck is appended to.

    Returns:
        The argument vector, or None when the image declares no `CMD`-form healthcheck.
    """
    healthcheck = json.loads(docker("image", "inspect", "--format", "{{json .Config.Healthcheck}}", image))
    test = (healthcheck or {}).get("Test") or []
    if not test or test[0] != HEALTHCHECK_FORM:
        problems.append(
            f"{image} declares no {HEALTHCHECK_FORM}-form healthcheck ({test or 'nothing'}) — "
            f"this read no signal in either direction"
        )
        return None
    return test[1:]


def address(container: str) -> str:
    """Return the host address the container's port is published on.

    Args:
        container: The container id or name.

    Returns:
        The `host:port` address.
    """
    return docker("port", container, "8080/tcp").strip().split("\n")[0]


def wait_ready(base: str, problems: list[str]) -> bool:
    """Poll liveness until the container answers, or report that it never did.

    Args:
        base: The `host:port` to poll.
        problems: The list a failure to answer is appended to.

    Returns:
        True once the container answers 200, False when the timeout passes.
    """
    deadline = time.monotonic() + READY_TIMEOUT
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(f"http://{base}{HEALTH_URL}", timeout=5) as response:
                if response.status == 200:
                    return True
        except (OSError, urllib.error.HTTPError):
            pass
        time.sleep(READY_INTERVAL)
    problems.append(f"no 200 from {HEALTH_URL} within {READY_TIMEOUT:.0f}s — this judged no serving container")
    return False


def check_serving(image: str, vector: list[str], problems: list[str]) -> None:
    """Check that the declared healthcheck exits 0 inside a serving container.

    Args:
        image: The image reference to run.
        vector: The healthcheck's argument vector.
        problems: The list a failed assertion is appended to.
    """
    container = docker("run", "--rm", "--detach", "--publish", "127.0.0.1::8080", image).strip()
    try:
        if not wait_ready(address(container), problems):
            return
        status, detail, _ = run("exec", container, *vector)
        if status != 0:
            problems.append(
                f"the declared healthcheck exited {status} ({detail}) in a container answering "
                f"{HEALTH_URL} — the signal reports unhealthy while the backend serves"
            )
    finally:
        docker("stop", "--timeout", "2", container)


def check_not_serving(image: str, vector: list[str], problems: list[str]) -> None:
    """Check that the declared healthcheck exits non-zero where nothing is serving.

    Args:
        image: The image reference to run.
        vector: The healthcheck's argument vector.
        problems: The list a failed assertion is appended to.
    """
    status, detail, _ = run("run", "--rm", "--entrypoint", vector[0], image, *vector[1:])
    if status in DOCKER_RESERVED:
        problems.append(
            f"the declared healthcheck could not be run on its own ({status}: {detail}) — this "
            f"judged nothing about the unhealthy direction"
        )
    elif status == 0:
        problems.append(
            "the declared healthcheck exited 0 with nothing listening — the signal reports "
            "healthy in both states, so a healthy verdict from it means nothing"
        )


def main() -> int:
    """Assert the image's declared healthcheck reports healthy while serving and unhealthy otherwise.

    Returns:
        The process exit status.
    """
    image = sys.argv[1] if len(sys.argv) > 1 else DEFAULT_IMAGE

    problems = []
    try:
        vector = declared(image, problems)
        if vector is not None:
            check_serving(image, vector, problems)
            check_not_serving(image, vector, problems)
    except DockerError as error:
        problems.append(f"{error} — this judged no image")

    if problems:
        return fail(problems)
    print(f"{image}'s declared healthcheck exits 0 in a serving container and non-zero where nothing is listening")
    return 0


if __name__ == "__main__":
    sys.exit(main())
