#!/usr/bin/env python3
"""The image comes up and serves on the architecture it was built for.

SRS019<!-- The backend runs on every supported architecture --> is settled one architecture at a
time, by a matrix that builds the image for each and runs this over what it loaded. What a leg has
to establish about its own artifact is that it runs at all, two ways:

- **It answers on its port.** A container is started with its port published and asked for liveness
  until it answers or the bound elapses. A binary built for another architecture, or one that cannot
  start under the emulation a foreign leg runs on, never answers here.
- **It answers the healthcheck it declares itself.** The vector the image's own `HEALTHCHECK`
  carries, run inside the container: the image's binary started a second time, on the container's
  architecture rather than this host's, asking the serving process the question a deployment's
  orchestrator asks.

**The architecture is the caller's.** This is handed an image ref and nothing else, so what
architecture was smoke-tested is decided by the leg that built the ref; the image's declared platform
is printed rather than asserted, there being nothing here to assert it against.

Deliberately not a re-run of the property harnesses beside it: coming up and serving is what varies
with architecture, and the configuration, layer and isolation obligations hold of the image on either.

Usage: smoke.py [image-ref]
"""

import json
import subprocess
import sys
import time
import urllib.error
import urllib.request

DEFAULT_IMAGE = "wisekiosk:citest"

HEALTH_URL = "/healthz"

# How long a container is given to answer, and how often it is asked. A bound rather than a wait: a
# container that never answers must fail this rather than hang the gate.
READY_TIMEOUT = 30.0
READY_INTERVAL = 0.2

# What the declared healthcheck's argument vector is introduced by, and is not part of.
HEALTHCHECK_FORMS = {"CMD", "CMD-SHELL", "NONE"}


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


def docker(*arguments: str) -> str:
    """Run a docker command and return its stdout.

    Args:
        *arguments: The arguments following `docker`.

    Returns:
        The decoded standard output.

    Raises:
        DockerError: If docker cannot be run or exits non-zero.
    """
    try:
        finished = subprocess.run(["docker", *arguments], capture_output=True)
    except OSError as error:
        raise DockerError(f"docker could not be run ({error})") from error
    if finished.returncode != 0:
        detail = finished.stderr.decode(errors="replace").strip().split("\n")[-1]
        raise DockerError(f"`docker {' '.join(arguments)}` exited {finished.returncode} ({detail})")
    return finished.stdout.decode(errors="replace")


def start(image: str) -> str:
    """Start a detached container from the image, its port published on an ephemeral loopback port.

    Args:
        image: The image reference to run.

    Returns:
        The container id.
    """
    return docker(
        "run",
        "--rm",
        "--detach",
        "--publish",
        "127.0.0.1::8080",
        image,
    ).strip()


def address(container: str) -> str:
    """Return the host address the container's port is published on.

    Args:
        container: The container id or name.

    Returns:
        The `host:port` address.
    """
    return docker("port", container, "8080/tcp").strip().split("\n")[0]


def fetch(base: str, path: str) -> int:
    """GET a path and return the status, with an HTTP error reported as a status rather than raised.

    Args:
        base: The `host:port` to fetch from.
        path: The URL path.

    Returns:
        The status code.
    """
    try:
        with urllib.request.urlopen(f"http://{base}{path}", timeout=5) as response:
            return response.status
    except urllib.error.HTTPError as error:
        return error.code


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
            status = fetch(base, HEALTH_URL)
        except OSError:
            time.sleep(READY_INTERVAL)
            continue
        if status == 200:
            return True
        time.sleep(READY_INTERVAL)
    problems.append(
        f"no 200 from {HEALTH_URL} within {READY_TIMEOUT:.0f}s — nothing this image was built for came up serving"
    )
    return False


def platform(image: str) -> str:
    """Return the platform the image declares, which is what a leg loaded rather than what it asked for.

    Args:
        image: The image reference to inspect.

    Returns:
        The platform as `os/architecture`.
    """
    return docker("image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image).strip()


def healthcheck(image: str, problems: list[str]) -> list[str] | None:
    """Return the argument vector the image's own HEALTHCHECK runs.

    Args:
        image: The image reference to inspect.
        problems: The list a missing healthcheck is appended to.

    Returns:
        The argument vector, or None when the image declares no runnable healthcheck.
    """
    declared = json.loads(docker("image", "inspect", "--format", "{{json .Config.Healthcheck}}", image))
    test = (declared or {}).get("Test") or []
    if not test or test[0] not in HEALTHCHECK_FORMS or test[0] == "NONE":
        problems.append(f"{image} declares no healthcheck to run — this cannot assert the container answers one")
        return None
    return test[1:]


def check_serving(image: str, problems: list[str]) -> None:
    """Check a container from the image answers on its port, and answers its declared healthcheck.

    Args:
        image: The image reference to run.
        problems: The list a failed assertion is appended to.
    """
    check = healthcheck(image, problems)
    container = start(image)
    try:
        if not wait_ready(address(container), problems):
            return
        if check is not None:
            try:
                docker("exec", container, *check)
            except DockerError as error:
                problems.append(f"the container failed the healthcheck the image declares: {error}")
    finally:
        docker("stop", "--timeout", "2", container)


def main() -> int:
    """Assert the image comes up, answers liveness and passes its declared healthcheck.

    Returns:
        The process exit status.
    """
    image = sys.argv[1] if len(sys.argv) > 1 else DEFAULT_IMAGE

    problems = []
    try:
        declared = platform(image)
        check_serving(image, problems)
    except DockerError as error:
        return fail([f"{error} — this judged no image"])

    if problems:
        return fail(problems)
    print(f"{image} ({declared}) came up, answered {HEALTH_URL}, and passed the healthcheck it declares")
    return 0


if __name__ == "__main__":
    sys.exit(main())
