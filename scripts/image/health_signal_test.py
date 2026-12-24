"""Tests of the health-signal harness, with docker, the network and the clock mocked."""

import itertools
import sys
from pathlib import Path
from unittest.mock import patch

import health_signal
import mock_docker
import pytest
from mock_docker import done, http_error, response

SCRIPT = Path(health_signal.__file__)


def test_run_returns_status_detail_and_stdout() -> None:
    """The outcome is returned whatever the status, with the last stderr line as detail."""
    with patch("subprocess.run", return_value=done(2, b"out", b"a\nb")):
        assert health_signal.run("ps") == (2, "b", "out")


def test_run_reports_a_command_that_cannot_run() -> None:
    """An OSError becomes a DockerError."""
    with (
        patch("subprocess.run", side_effect=OSError("missing")),
        pytest.raises(health_signal.DockerError, match="missing"),
    ):
        health_signal.run("ps")


def test_docker_returns_stdout_or_raises() -> None:
    """A zero exit returns stdout, a non-zero one raises with the detail."""
    with patch.object(health_signal, "run", return_value=(0, "", "out")):
        assert health_signal.docker("ps") == "out"
    with (
        patch.object(health_signal, "run", return_value=(4, "why", "")),
        pytest.raises(health_signal.DockerError, match=r"exited 4 \(why\)"),
    ):
        health_signal.docker("ps")


def test_declared_returns_the_cmd_vector() -> None:
    """A CMD-form healthcheck yields its vector."""
    problems: list[str] = []
    with patch.object(health_signal, "docker", return_value='{"Test": ["CMD", "/bin/probe", "-q"]}'):
        assert health_signal.declared("img", problems) == ["/bin/probe", "-q"]
    assert problems == []


def test_declared_reports_no_cmd_form() -> None:
    """A null, empty or shell-form healthcheck is reported and yields nothing."""
    for output in ("null", '{"Test": []}', '{"Test": ["CMD-SHELL", "x"]}'):
        problems: list[str] = []
        with patch.object(health_signal, "docker", return_value=output):
            assert health_signal.declared("img", problems) is None
        assert "declares no CMD-form healthcheck" in problems[0]


def test_address_takes_the_first_line() -> None:
    """Only the first published line is the address."""
    with patch.object(health_signal, "docker", return_value="127.0.0.1:9\n[::1]:9\n"):
        assert health_signal.address("c") == "127.0.0.1:9"


def test_wait_ready_answers_after_retries() -> None:
    """A non-200 and an unreachable answer are retried until a 200."""
    problems: list[str] = []
    with (
        patch("urllib.request.urlopen", side_effect=[response(503), http_error(500), OSError(), response(200)]),
        patch("time.sleep"),
    ):
        assert health_signal.wait_ready("h:1", problems)
    assert problems == []


def test_wait_ready_gives_up_at_the_timeout() -> None:
    """A container that never answers is reported."""
    problems: list[str] = []
    with (
        patch("urllib.request.urlopen", side_effect=OSError()),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
    ):
        assert not health_signal.wait_ready("h:1", problems)
    assert "no 200" in problems[0]


def test_check_serving_passes_on_a_zero_exit() -> None:
    """A zero exit in a serving container is no problem, and the container is stopped."""
    problems: list[str] = []
    with (
        patch.object(health_signal, "docker", return_value="c\n") as docker,
        patch.object(health_signal, "address", return_value="h:1"),
        patch.object(health_signal, "wait_ready", return_value=True),
        patch.object(health_signal, "run", return_value=(0, "", "")),
    ):
        health_signal.check_serving("img", ["probe"], problems)
    assert problems == []
    assert docker.call_args.args[:2] == ("stop", "--timeout")


def test_check_serving_reports_a_non_zero_exit() -> None:
    """A non-zero exit while serving is reported."""
    problems: list[str] = []
    with (
        patch.object(health_signal, "docker", return_value="c\n"),
        patch.object(health_signal, "address", return_value="h:1"),
        patch.object(health_signal, "wait_ready", return_value=True),
        patch.object(health_signal, "run", return_value=(1, "bad", "")),
    ):
        health_signal.check_serving("img", ["probe"], problems)
    assert "exited 1 (bad)" in problems[0]


def test_check_serving_stops_when_nothing_answers() -> None:
    """No answer means the healthcheck is never run."""
    with (
        patch.object(health_signal, "docker", return_value="c\n"),
        patch.object(health_signal, "address", return_value="h:1"),
        patch.object(health_signal, "wait_ready", return_value=False),
        patch.object(health_signal, "run") as run,
    ):
        health_signal.check_serving("img", ["probe"], [])
    run.assert_not_called()


def test_check_not_serving_reads_each_status() -> None:
    """Reserved codes and zero are reported; another non-zero code is the healthy answer."""
    cases = ((125, "could not be run on its own"), (0, "exited 0 with nothing listening"), (1, None))
    for status, expected in cases:
        problems: list[str] = []
        with patch.object(health_signal, "run", return_value=(status, "d", "")):
            health_signal.check_not_serving("img", ["probe", "-q"], problems)
        if expected is None:
            assert problems == []
        else:
            assert expected in problems[0]


def test_main_passes_and_reports() -> None:
    """A declared vector that checks clean prints the success line."""
    with (
        patch.object(health_signal, "declared", return_value=["probe"]),
        patch.object(health_signal, "check_serving"),
        patch.object(health_signal, "check_not_serving"),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(health_signal.main)
    assert status == 0
    assert "given:image's declared healthcheck exits 0" in out


def test_main_fails_without_a_declared_vector() -> None:
    """A missing declaration is a problem and nothing is run."""
    with (
        patch.object(health_signal, "declared", side_effect=lambda image, problems: problems.append("none")),
        patch.object(health_signal, "check_serving") as serving,
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(health_signal.main)
    assert status == 1
    assert "none" in err
    serving.assert_not_called()


def test_main_reports_a_docker_failure() -> None:
    """A DockerError becomes a problem that judged no image."""
    with (
        patch.object(health_signal, "declared", side_effect=health_signal.DockerError("down")),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(health_signal.main)
    assert status == 1
    assert "down — this judged no image" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
