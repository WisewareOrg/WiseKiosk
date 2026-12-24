"""Tests of the two-instances harness, with docker, the network and the clock mocked."""

import itertools
import sys
from pathlib import Path
from unittest.mock import patch

import mock_docker
import pytest
import two_instances as subject
from mock_docker import done, http_error, response

SCRIPT = Path(subject.__file__)


def test_fail_prints_each_problem() -> None:
    """The count and every problem go to stderr, and the status is 1."""
    status, _, err = mock_docker.capture(lambda: subject.fail(["a", "b"]))
    assert status == 1
    assert err == "2 problem(s):\n  a\n  b\n"


def test_docker_returns_stdout() -> None:
    """A zero exit returns the decoded stdout."""
    with patch("subprocess.run", return_value=done(out=b"abc")):
        assert subject.docker("ps") == "abc"


def test_docker_reports_a_command_that_cannot_run() -> None:
    """An OSError becomes a DockerError."""
    with patch("subprocess.run", side_effect=OSError("missing")), pytest.raises(subject.DockerError, match="missing"):
        subject.docker("ps")


def test_docker_reports_a_failure_with_its_last_stderr_line() -> None:
    """A non-zero exit is reported with the last line of stderr."""
    with (
        patch("subprocess.run", return_value=done(3, err=b"first\nlast")),
        pytest.raises(subject.DockerError, match=r"exited 3 \(last\)"),
    ):
        subject.docker("ps")


def test_start_mounts_the_fixture_read_only() -> None:
    """The fixture is a read-only volume and the id is stripped."""
    with patch.object(subject, "docker", return_value="id\n") as docker:
        assert subject.start("img", Path("/host/c.json")) == "id"
    assert "/host/c.json:/srv/kiosk/config.json:ro" in docker.call_args.args


def test_address_takes_the_first_published_line() -> None:
    """Only the first line of `docker port` is the address."""
    with patch.object(subject, "docker", return_value="127.0.0.1:1\n[::1]:1\n"):
        assert subject.address("c") == "127.0.0.1:1"


def test_fetch_returns_status_and_body_and_reports_an_http_error_as_a_status() -> None:
    """A success and an HTTP error both yield status and body."""
    with patch("urllib.request.urlopen", return_value=response(200, b"body")):
        assert subject.fetch("h:1", "/p") == (200, b"body")
    with patch("urllib.request.urlopen", side_effect=http_error(404, b"none")):
        assert subject.fetch("h:1", "/p") == (404, b"none")


def test_wait_ready_answers_after_retries() -> None:
    """An unreachable then a non-200 then a 200 answer is ready."""
    problems: list[str] = []
    with patch.object(subject, "fetch", side_effect=[OSError(), (503, b""), (200, b"")]), patch("time.sleep"):
        assert subject.wait_ready("h:1", problems)
    assert problems == []


def test_wait_ready_gives_up_at_the_timeout() -> None:
    """A container that never answers is reported."""
    problems: list[str] = []
    with (
        patch.object(subject, "fetch", side_effect=OSError()),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
    ):
        assert not subject.wait_ready("h:1", problems)
    assert "no 200" in problems[0]


def test_check_volumes_reports_a_declared_volume() -> None:
    """A declared volume is a problem; none is clean."""
    problems: list[str] = []
    with patch.object(subject, "docker", return_value='{"/b": {}, "/a": {}}'):
        subject.check_volumes("img", problems)
    assert "volume(s) /a, /b" in problems[0]
    problems = []
    with patch.object(subject, "docker", return_value="null"):
        subject.check_volumes("img", problems)
    assert problems == []


def test_healthcheck_returns_the_vector_or_reports() -> None:
    """A runnable declaration yields its vector; others are reported."""
    problems: list[str] = []
    with patch.object(subject, "docker", return_value='{"Test": ["CMD", "probe"]}'):
        assert subject.healthcheck("img", problems) == ["probe"]
    assert problems == []
    for output in ("null", '{"Test": []}', '{"Test": ["NONE"]}', '{"Test": ["X"]}'):
        with patch.object(subject, "docker", return_value=output):
            assert subject.healthcheck("img", problems) is None
    assert len(problems) == 4


def make_fixtures(directory: Path, bodies: tuple[bytes, bytes]) -> list[Path]:
    """Write the two configuration fixtures.

    Args:
        directory: The directory to write into.
        bodies: The contents of each fixture.

    Returns:
        The two fixture paths.
    """
    paths = []
    for index, body in enumerate(bodies):
        path = directory / f"config-{index}.json"
        path.write_bytes(body)
        paths.append(path)
    return paths


def isolation(
    tmp_path: Path,
    served: list[object],
    ready: bool = True,
    check: list[str] | None = None,
    exec_error: Exception | None = None,
    bodies: tuple[bytes, bytes] = (b"zero", b"one"),
) -> tuple[list[str], list[tuple[str, ...]]]:
    """Run `check_isolation` over mocks.

    Args:
        tmp_path: A temporary directory for the fixtures.
        served: The answers `fetch` gives in order.
        ready: Whether each instance answers.
        check: The declared healthcheck vector, or None.
        exec_error: The error running the healthcheck raises, if any.
        bodies: The contents of each fixture.

    Returns:
        The recorded problems and the docker commands run.
    """
    problems: list[str] = []
    commands: list[tuple[str, ...]] = []

    def docker(*arguments: str) -> str:
        """Record the command, failing the exec with the error given.

        Args:
            *arguments: The docker arguments.

        Returns:
            An empty string.

        Raises:
            Exception: The error given for the exec.
        """
        commands.append(arguments)
        if arguments[0] == "exec" and exec_error is not None:
            raise exec_error
        return ""

    with (
        patch.object(subject, "healthcheck", return_value=check),
        patch.object(subject, "start", side_effect=["c0", "c1"]),
        patch.object(subject, "address", side_effect=["h:0", "h:1"]),
        patch.object(subject, "wait_ready", return_value=ready),
        patch.object(subject, "fetch", side_effect=served),
        patch.object(subject, "docker", side_effect=docker),
    ):
        subject.check_isolation("img", make_fixtures(tmp_path, bodies), problems)
    return problems, commands


def test_check_isolation_passes_for_two_instances_serving_their_own(tmp_path: Path) -> None:
    """Each serves its own bytes and the survivor stays up.

    Args:
        tmp_path: A temporary directory.
    """
    problems, commands = isolation(tmp_path, [(200, b"zero"), (200, b"one"), (200, b"zero")], check=["probe"])
    assert problems == []
    assert [command[0] for command in commands] == ["stop", "exec", "stop"]
    assert commands[0][-1] == "c1"


def test_check_isolation_skips_the_exec_without_a_healthcheck(tmp_path: Path) -> None:
    """With no declared healthcheck nothing is exec'd.

    Args:
        tmp_path: A temporary directory.
    """
    problems, commands = isolation(tmp_path, [(200, b"zero"), (200, b"one"), (200, b"zero")])
    assert problems == []
    assert "exec" not in [command[0] for command in commands]


def test_check_isolation_stops_when_an_instance_never_answers(tmp_path: Path) -> None:
    """No answer ends the check and stops both instances.

    Args:
        tmp_path: A temporary directory.
    """
    problems, commands = isolation(tmp_path, [], ready=False)
    assert problems == []
    assert [command[-1] for command in commands] == ["c0", "c1"]


def test_check_isolation_reports_a_non_200_configuration(tmp_path: Path) -> None:
    """An instance that does not serve its configuration ends the check.

    Args:
        tmp_path: A temporary directory.
    """
    problems, _ = isolation(tmp_path, [(500, b"")])
    assert "answered 500, expected 200" in problems[0]


def test_check_isolation_reports_a_wrong_and_a_reflected_configuration(tmp_path: Path) -> None:
    """Bytes that are not the fixture's, and the other instance's bytes, are each reported.

    Args:
        tmp_path: A temporary directory.
    """
    problems, _ = isolation(tmp_path, [(200, b"one"), (200, b"one"), (200, b"zero")])
    assert "instance 0 serves 3 byte(s) that are not its own" in problems[0]
    assert "instance 0 serves the other instance's configuration" in problems[1]
    assert len(problems) == 2


def test_check_isolation_reports_a_survivor_failing_its_healthcheck(tmp_path: Path) -> None:
    """A failing exec in the survivor is reported.

    Args:
        tmp_path: A temporary directory.
    """
    problems, _ = isolation(
        tmp_path,
        [(200, b"zero"), (200, b"one"), (200, b"zero")],
        check=["probe"],
        exec_error=subject.DockerError("nope"),
    )
    assert "surviving instance failed its declared healthcheck: nope" in problems[0]


def test_check_isolation_reports_a_survivor_that_stops_serving_or_changes(tmp_path: Path) -> None:
    """A non-200 and a changed body after the stop are each reported.

    Args:
        tmp_path: A temporary directory.
    """
    problems, _ = isolation(tmp_path, [(200, b"zero"), (200, b"one"), (503, b"")])
    assert "answered 503 at /config.json after the other stopped" in problems[0]
    problems, _ = isolation(tmp_path, [(200, b"zero"), (200, b"one"), (200, b"xx")])
    assert "served 2 byte(s) at /config.json that are not its own" in problems[0]


def test_main_passes_and_reports() -> None:
    """Both checks clean prints the success line."""
    with (
        patch.object(subject, "check_volumes"),
        patch.object(subject, "check_isolation"),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(subject.main)
    assert status == 0
    assert "two instances of given:image each served only their own" in out


def test_main_fails_on_a_problem() -> None:
    """A recorded problem fails the run."""
    with (
        patch.object(subject, "check_volumes", side_effect=lambda image, problems: problems.append("bad")),
        patch.object(subject, "check_isolation"),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(subject.main)
    assert status == 1
    assert "1 problem(s):\n  bad" in err


def test_main_reports_a_docker_failure() -> None:
    """A DockerError becomes a problem that judged no image."""
    with (
        patch.object(subject, "check_volumes", side_effect=subject.DockerError("down")),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(subject.main)
    assert status == 1
    assert "down — this judged no image" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
