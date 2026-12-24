"""Tests of the image smoke harness, with docker, the network and the clock mocked."""

import itertools
import json
import sys
from pathlib import Path
from unittest.mock import patch

import mock_docker
import pytest
from mock_docker import done, http_error, response

SCRIPT = Path(__file__).with_name("smoke.py")
smoke = mock_docker.load(SCRIPT, "image_smoke")


def test_fail_prints_each_problem() -> None:
    """The count and every problem go to stderr, and the status is 1."""
    status, _, err = mock_docker.capture(lambda: smoke.fail(["a", "b"]))
    assert status == 1
    assert err == "2 problem(s):\n  a\n  b\n"


def test_docker_returns_stdout() -> None:
    """A zero exit returns the decoded stdout."""
    with patch("subprocess.run", return_value=done(out=b"abc")):
        assert smoke.docker("ps") == "abc"


def test_docker_reports_a_command_that_cannot_run() -> None:
    """An OSError becomes a DockerError."""
    with patch("subprocess.run", side_effect=OSError("missing")), pytest.raises(smoke.DockerError, match="missing"):
        smoke.docker("ps")


def test_docker_reports_a_failure_with_its_last_stderr_line() -> None:
    """A non-zero exit is reported with the last line of stderr."""
    with (
        patch("subprocess.run", return_value=done(3, err=b"first\nlast")),
        pytest.raises(smoke.DockerError, match=r"exited 3 \(last\)"),
    ):
        smoke.docker("ps")


def test_start_publishes_on_an_ephemeral_loopback_port() -> None:
    """The container is started detached with its port published, and the id is stripped."""
    with patch.object(smoke, "docker", return_value="id\n") as docker:
        assert smoke.start("img") == "id"
    assert "127.0.0.1::8080" in docker.call_args.args


def test_address_takes_the_first_published_line() -> None:
    """Only the first line of `docker port` is the address."""
    with patch.object(smoke, "docker", return_value="127.0.0.1:1\n[::1]:1\n"):
        assert smoke.address("c") == "127.0.0.1:1"


def test_fetch_returns_a_status_and_reports_an_http_error_as_one() -> None:
    """A success and an HTTP error both yield their status."""
    with patch("urllib.request.urlopen", return_value=response(200)):
        assert smoke.fetch("h:1", "/p") == 200
    with patch("urllib.request.urlopen", side_effect=http_error(404)):
        assert smoke.fetch("h:1", "/p") == 404


def test_wait_ready_answers_after_retries() -> None:
    """An unreachable then a non-200 then a 200 answer is ready."""
    problems: list[str] = []
    with patch.object(smoke, "fetch", side_effect=[OSError(), 503, 200]), patch("time.sleep"):
        assert smoke.wait_ready("h:1", problems)
    assert problems == []


def test_wait_ready_gives_up_at_the_timeout() -> None:
    """A container that never answers is reported."""
    problems: list[str] = []
    with (
        patch.object(smoke, "fetch", side_effect=OSError()),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
    ):
        assert not smoke.wait_ready("h:1", problems)
    assert "no 200" in problems[0]


def test_platform_is_the_declared_one() -> None:
    """The platform is read from the image's own declaration."""
    with patch.object(smoke, "docker", return_value="linux/arm64\n"):
        assert smoke.platform("img") == "linux/arm64"


def test_healthcheck_returns_the_vector_of_a_runnable_declaration() -> None:
    """CMD and CMD-SHELL declarations yield their vector."""
    for test in (["CMD", "probe", "-q"], ["CMD-SHELL", "probe -q"]):
        problems: list[str] = []
        declared = json.dumps({"Test": test})
        with patch.object(smoke, "docker", return_value=declared):
            assert smoke.healthcheck("img", problems) == test[1:]
        assert problems == []


def test_healthcheck_reports_a_declaration_that_cannot_be_run() -> None:
    """A null, empty, NONE or unknown-form healthcheck is reported and yields nothing."""
    for output in ("null", '{"Test": []}', '{"Test": ["NONE"]}', '{"Test": ["X", "y"]}'):
        problems: list[str] = []
        with patch.object(smoke, "docker", return_value=output):
            assert smoke.healthcheck("img", problems) is None
        assert "declares no healthcheck to run" in problems[0]


def serving(ready: bool, check: list[str] | None, exec_error: Exception | None = None) -> list[str]:
    """Run `check_serving` over mocks and return the problems it recorded.

    Args:
        ready: Whether the container answers.
        check: The declared healthcheck vector, or None.
        exec_error: The error running the healthcheck raises, if any.

    Returns:
        The recorded problems.
    """
    problems: list[str] = []

    def docker(*arguments: str) -> str:
        """Answer the exec with the error, if any.

        Args:
            *arguments: The docker arguments.

        Returns:
            An empty string.

        Raises:
            Exception: The error given for the exec.
        """
        if arguments[0] == "exec" and exec_error is not None:
            raise exec_error
        return ""

    with (
        patch.object(smoke, "healthcheck", return_value=check),
        patch.object(smoke, "start", return_value="c"),
        patch.object(smoke, "address", return_value="h:1"),
        patch.object(smoke, "wait_ready", return_value=ready),
        patch.object(smoke, "docker", side_effect=docker),
    ):
        smoke.check_serving("img", problems)
    return problems


def test_check_serving_passes_when_the_healthcheck_passes() -> None:
    """A serving container passing its healthcheck is no problem."""
    assert serving(True, ["probe"]) == []


def test_check_serving_skips_the_healthcheck_when_none_is_declared() -> None:
    """With no healthcheck there is nothing to exec."""
    assert serving(True, None) == []


def test_check_serving_reports_a_failed_healthcheck() -> None:
    """A healthcheck that fails is reported."""
    problems = serving(True, ["probe"], smoke.DockerError("nope"))
    assert "failed the healthcheck the image declares: nope" in problems[0]


def test_check_serving_stops_when_nothing_answers() -> None:
    """No answer means no healthcheck is run."""
    assert serving(False, ["probe"], smoke.DockerError("never run")) == []


def test_main_passes_and_reports() -> None:
    """A serving image prints its platform and the success line."""
    with (
        patch.object(smoke, "platform", return_value="linux/amd64"),
        patch.object(smoke, "check_serving"),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(smoke.main)
    assert status == 0
    assert "given:image (linux/amd64) came up" in out


def test_main_fails_on_a_problem() -> None:
    """A recorded problem fails the run."""
    with (
        patch.object(smoke, "platform", return_value="p"),
        patch.object(smoke, "check_serving", side_effect=lambda image, problems: problems.append("bad")),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(smoke.main)
    assert status == 1
    assert "1 problem(s):\n  bad" in err


def test_main_reports_a_docker_failure() -> None:
    """A DockerError judged no image."""
    with patch.object(smoke, "platform", side_effect=smoke.DockerError("down")), patch.object(sys, "argv", ["x"]):
        status, _, err = mock_docker.capture(smoke.main)
    assert status == 1
    assert "down — this judged no image" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
