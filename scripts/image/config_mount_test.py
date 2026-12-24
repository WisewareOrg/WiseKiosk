"""Tests of the configuration-mount harness, with docker, the network and the clock mocked."""

import itertools
import sys
from pathlib import Path
from unittest.mock import patch

import config_mount
import mock_docker
import pytest
from mock_docker import done, http_error, response

SCRIPT = Path(config_mount.__file__)


def test_docker_returns_stdout() -> None:
    """A zero exit returns the decoded stdout."""
    with patch("subprocess.run", return_value=done(out=b"abc")):
        assert config_mount.docker("ps") == "abc"


def test_docker_reports_a_command_that_cannot_run() -> None:
    """An OSError becomes a DockerError."""
    with (
        patch("subprocess.run", side_effect=OSError("missing")),
        pytest.raises(config_mount.DockerError, match="missing"),
    ):
        config_mount.docker("ps")


def test_docker_reports_a_failure_with_its_last_stderr_line() -> None:
    """A non-zero exit is reported with the last line of stderr."""
    with (
        patch("subprocess.run", return_value=done(3, err=b"first\nlast")),
        pytest.raises(config_mount.DockerError, match=r"exited 3 \(last\)"),
    ):
        config_mount.docker("ps")


def test_start_mounts_the_fixture_read_only() -> None:
    """A mount is passed as a read-only volume and the id is stripped."""
    with patch.object(config_mount, "docker", return_value="id\n") as docker:
        assert config_mount.start("img", Path("/host/config.json")) == "id"
    assert "/host/config.json:/srv/kiosk/config.json:ro" in docker.call_args.args


def test_start_without_a_mount_passes_no_volume() -> None:
    """No mount, no volume argument."""
    with patch.object(config_mount, "docker", return_value="id\n") as docker:
        config_mount.start("img", None)
    assert "--volume" not in docker.call_args.args


def test_address_takes_the_first_published_line() -> None:
    """Only the first line of `docker port` is the address."""
    with patch.object(config_mount, "docker", return_value="127.0.0.1:1\n[::1]:1\n"):
        assert config_mount.address("c") == "127.0.0.1:1"


def test_fetch_returns_status_and_body() -> None:
    """A success returns its status and body."""
    with patch("urllib.request.urlopen", return_value=response(200, b"body")):
        assert config_mount.fetch("h:1", "/p") == (200, b"body")


def test_fetch_reports_an_http_error_as_a_status() -> None:
    """An HTTP error is a status, not an exception."""
    with patch("urllib.request.urlopen", side_effect=http_error(404, b"none")):
        assert config_mount.fetch("h:1", "/p") == (404, b"none")


def test_wait_ready_answers_after_retries() -> None:
    """An unreachable then a non-200 then a 200 answer is ready."""
    problems: list[str] = []
    with (
        patch.object(config_mount, "fetch", side_effect=[OSError(), (503, b""), (200, b"")]),
        patch("time.sleep"),
    ):
        assert config_mount.wait_ready("h:1", problems)
    assert problems == []


def test_wait_ready_gives_up_at_the_timeout() -> None:
    """A container that never answers is reported."""
    problems: list[str] = []
    with (
        patch.object(config_mount, "fetch", side_effect=OSError()),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
    ):
        assert not config_mount.wait_ready("h:1", problems)
    assert "no 200" in problems[0]


def test_check_mounted_passes_on_identical_bytes(tmp_path: Path) -> None:
    """The mounted bytes served back are no problem.

    Args:
        tmp_path: A temporary directory.
    """
    fixture = tmp_path / "config.json"
    fixture.write_bytes(b"{}")
    problems: list[str] = []
    with (
        patch.object(config_mount, "start", return_value="c"),
        patch.object(config_mount, "address", return_value="h:1"),
        patch.object(config_mount, "wait_ready", return_value=True),
        patch.object(config_mount, "fetch", return_value=(200, b"{}")),
        patch.object(config_mount, "docker") as docker,
    ):
        config_mount.check_mounted("img", fixture, problems)
    assert problems == []
    docker.assert_called_once_with("stop", "--timeout", "2", "c")


def test_check_mounted_reports_a_status_and_a_byte_difference(tmp_path: Path) -> None:
    """A non-200 and a differing body are each reported.

    Args:
        tmp_path: A temporary directory.
    """
    fixture = tmp_path / "config.json"
    fixture.write_bytes(b"{}")
    for served, expected in (((500, b""), "answered 500"), ((200, b"[]"), "not the mounted fixture's")):
        problems: list[str] = []
        with (
            patch.object(config_mount, "start", return_value="c"),
            patch.object(config_mount, "address", return_value="h:1"),
            patch.object(config_mount, "wait_ready", return_value=True),
            patch.object(config_mount, "fetch", return_value=served),
            patch.object(config_mount, "docker"),
        ):
            config_mount.check_mounted("img", fixture, problems)
        assert expected in problems[0]


def test_check_mounted_stops_at_a_container_that_never_answers(tmp_path: Path) -> None:
    """No answer means nothing is fetched, and the container is stopped.

    Args:
        tmp_path: A temporary directory.
    """
    with (
        patch.object(config_mount, "start", return_value="c"),
        patch.object(config_mount, "address", return_value="h:1"),
        patch.object(config_mount, "wait_ready", return_value=False),
        patch.object(config_mount, "fetch") as fetch,
        patch.object(config_mount, "docker") as docker,
    ):
        config_mount.check_mounted("img", tmp_path / "config.json", [])
    fetch.assert_not_called()
    docker.assert_called_once()


def test_check_unmounted_expects_404() -> None:
    """A 404 passes; anything else is reported; no answer stops early."""
    cases = (((404, b""), True, None), ((200, b"xx"), True, "expected 404"), ((0, b""), False, None))
    for served, ready, expected in cases:
        problems: list[str] = []
        with (
            patch.object(config_mount, "start", return_value="c"),
            patch.object(config_mount, "address", return_value="h:1"),
            patch.object(config_mount, "wait_ready", return_value=ready),
            patch.object(config_mount, "fetch", return_value=served),
            patch.object(config_mount, "docker"),
        ):
            config_mount.check_unmounted("img", problems)
        if expected is None:
            assert problems == []
        else:
            assert expected in problems[0]


def test_main_passes_and_reports() -> None:
    """Both checks clean prints the success line and exits 0."""
    with (
        patch.object(config_mount, "check_mounted"),
        patch.object(config_mount, "check_unmounted"),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(config_mount.main)
    assert status == 0
    assert "given:image serves the mounted configuration" in out


def test_main_fails_on_a_problem() -> None:
    """A recorded problem is printed and fails the run."""
    with (
        patch.object(
            config_mount, "check_mounted", side_effect=lambda image, fixture, problems: problems.append("bad")
        ),
        patch.object(config_mount, "check_unmounted"),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(config_mount.main)
    assert status == 1
    assert "1 problem(s):\n  bad" in err


def test_main_reports_a_docker_failure() -> None:
    """A DockerError becomes a problem that judged no image."""
    with (
        patch.object(config_mount, "check_mounted", side_effect=config_mount.DockerError("down")),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(config_mount.main)
    assert status == 1
    assert "down — this judged no image" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
