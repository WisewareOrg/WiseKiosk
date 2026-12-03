#!/usr/bin/env python3
"""The image's health signal moves with the backend: healthy while it serves, unhealthy while it
does not.

docs/CI.md § Deployment and bring-up: a signal only ever observed in the healthy state cannot be
told from a hardcoded success. Both states are read from one command — the argument vector the
image's own `HEALTHCHECK` declares, rather than a command restated here, so what is asserted is the
signal a container runtime reports on.

- **Serving.** The declared vector, run inside a container that answers liveness, exits 0.
- **Not serving.** The same vector, run in a container of its own where nothing is listening, exits
  non-zero. A container's health is judged from inside its own network namespace, which is what
  makes the second direction a container rather than a stopped server.
- **Wedged.** The same vector, run in a container where a listener accepts on the service port and
  never answers, exits non-zero within a window. The window is what asserts the declaration bounds
  a process alive but wedged (ADR 0020 rev 6): an exit slower than the upper bound means no bound
  is declared, and one faster than the lower bound means the probe was refused or never ran, which
  judges nothing about this direction. Only the exec is timed, not the container's start.

Docker reserves 125, 126 and 127 for a container that never ran the command; the second and third
directions treat those as having judged nothing, so a vector that cannot be executed does not read as a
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

# The window the wedged direction's exec must return in. ADR 0020 rev 6 bounds it at two seconds;
# the upper bound leaves headroom for `docker exec` on a loaded runner, and busybox wget's own
# default is far longer, so a declaration missing its bound exceeds it.
WEDGED_MIN = 1.5
WEDGED_MAX = 10.0
# How long past the window the exec is let run before it is abandoned and counted as over it, so a
# declaration with no bound fails the check rather than holding it for wget's own default.
WEDGED_GRACE = 5.0

# The listener for the wedged direction: it accepts one connection and holds it open unanswered.
WEDGED_LISTENER = "sleep 600 | nc -l -p 8080 >/dev/null"

# The service port, 8080, as it appears in /proc/net/tcp and tcp6.
LISTEN_PATTERN = ":1F90 .* 0A "

# What docker returns when the container did not run the command it was given.
DOCKER_RESERVED = {125, 126, 127}


def fail(problems):
    print(f"{len(problems)} problem(s):", file=sys.stderr)
    for problem in problems:
        print(f"  {problem}", file=sys.stderr)
    return 1


class DockerError(Exception):
    """A docker command that did not run, or did not succeed."""


def run(*arguments, timeout=None):
    """A docker command's exit status and stderr, whatever the status.

    A command still running at `timeout` seconds is reported with status None."""
    try:
        finished = subprocess.run(["docker", *arguments], capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        return None, "", ""
    except OSError as error:
        raise DockerError(f"docker could not be run ({error})") from error
    detail = finished.stderr.decode(errors="replace").strip().split("\n")[-1]
    return finished.returncode, detail, finished.stdout.decode(errors="replace")


def docker(*arguments):
    """A docker command's stdout."""
    status, detail, stdout = run(*arguments)
    if status != 0:
        raise DockerError(f"`docker {' '.join(arguments)}` exited {status} ({detail})")
    return stdout


def declared(image, problems):
    """The argument vector the image's own HEALTHCHECK runs."""
    healthcheck = json.loads(
        docker("image", "inspect", "--format", "{{json .Config.Healthcheck}}", image)
    )
    test = (healthcheck or {}).get("Test") or []
    if not test or test[0] != HEALTHCHECK_FORM:
        problems.append(
            f"{image} declares no {HEALTHCHECK_FORM}-form healthcheck ({test or 'nothing'}) — "
            f"this read no signal in either direction"
        )
        return None
    return test[1:]


def address(container):
    """The host address the container's port is published on."""
    return docker("port", container, "8080/tcp").strip().split("\n")[0]


def wait_ready(base, problems):
    """Poll liveness until the container answers, or report that it never did."""
    deadline = time.monotonic() + READY_TIMEOUT
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(f"http://{base}{HEALTH_URL}", timeout=5) as response:
                if response.status == 200:
                    return True
        except (OSError, urllib.error.HTTPError):
            pass
        time.sleep(READY_INTERVAL)
    problems.append(
        f"no 200 from {HEALTH_URL} within {READY_TIMEOUT:.0f}s — this judged no serving container"
    )
    return False


def check_serving(image, vector, problems):
    """A container that is serving reports healthy."""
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


def check_not_serving(image, vector, problems):
    """The same signal, where nothing is serving, reports unhealthy."""
    status, detail, _ = run("run", "--rm", "--entrypoint", vector[0], image, *vector[1:])
    if status in DOCKER_RESERVED:
        problems.append(
            f"the declared healthcheck could not be run on its own ({status}: {detail}) — this "
            f"judged nothing about the unhealthy direction"
        )
    elif status == 0:
        problems.append(
            f"the declared healthcheck exited 0 with nothing listening — the signal reports "
            f"healthy in both states, so a healthy verdict from it means nothing"
        )


def wait_listening(container, problems):
    """Poll until something listens on the service port, without connecting to it."""
    deadline = time.monotonic() + READY_TIMEOUT
    while time.monotonic() < deadline:
        status, _, _ = run(
            "exec", container, "grep", "-q", LISTEN_PATTERN, "/proc/net/tcp", "/proc/net/tcp6"
        )
        if status == 0:
            return True
        time.sleep(READY_INTERVAL)
    problems.append(
        f"nothing listening on the service port within {READY_TIMEOUT:.0f}s — this judged nothing "
        f"about the wedged direction"
    )
    return False


def check_wedged(image, vector, problems):
    """The same signal, against a process that never answers, reports unhealthy within the window."""
    container = docker(
        "run", "--rm", "--detach", "--entrypoint", "/bin/sh", image, "-c", WEDGED_LISTENER
    ).strip()
    try:
        if not wait_listening(container, problems):
            return
        started = time.monotonic()
        status, detail, _ = run("exec", container, *vector, timeout=WEDGED_MAX + WEDGED_GRACE)
        elapsed = time.monotonic() - started
    finally:
        docker("stop", "--timeout", "2", container)
    window = f"the window is {WEDGED_MIN}s to {WEDGED_MAX}s"
    if status is None or (status != 0 and elapsed > WEDGED_MAX):
        problems.append(
            f"the declared healthcheck took {elapsed:.1f}s or more against a listener that never "
            f"answers; {window} — the declaration carries no bound on a wedged process"
        )
    elif status in DOCKER_RESERVED:
        problems.append(
            f"the declared healthcheck could not be run in the wedged container ({status}: "
            f"{detail}) — this judged nothing about the wedged direction"
        )
    elif status == 0:
        problems.append(
            f"the declared healthcheck exited 0 against a listener that never answers, after "
            f"{elapsed:.1f}s — the signal reports healthy for a wedged process"
        )
    elif elapsed < WEDGED_MIN:
        problems.append(
            f"the declared healthcheck exited {status} after {elapsed:.1f}s against a listener "
            f"that never answers; {window} — the probe was refused or never ran, so this judged "
            f"nothing about the wedged direction"
        )


def main():
    image = sys.argv[1] if len(sys.argv) > 1 else DEFAULT_IMAGE

    problems = []
    try:
        vector = declared(image, problems)
        if vector is not None:
            check_serving(image, vector, problems)
            check_not_serving(image, vector, problems)
            check_wedged(image, vector, problems)
    except DockerError as error:
        problems.append(f"{error} — this judged no image")

    if problems:
        return fail(problems)
    print(
        f"{image}'s declared healthcheck exits 0 in a serving container, non-zero where nothing is "
        f"listening, and non-zero within {WEDGED_MIN}s to {WEDGED_MAX}s against a process that never "
        f"answers"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
