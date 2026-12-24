"""Tests of the non-root harness, with docker mocked and the Dockerfile in a temporary directory."""

import sys
from pathlib import Path
from unittest.mock import patch

import mock_docker
import nonroot_uid
from mock_docker import done

SCRIPT = Path(nonroot_uid.__file__)


def test_docker_returns_stdout() -> None:
    """A zero exit returns the decoded stdout."""
    problems: list[str] = []
    with patch("subprocess.run", return_value=done(out=b"1000\n")):
        assert nonroot_uid.docker(["run"], problems) == "1000\n"
    assert problems == []


def test_docker_records_a_command_that_cannot_run() -> None:
    """An OSError is a problem and yields nothing."""
    problems: list[str] = []
    with patch("subprocess.run", side_effect=OSError("missing")):
        assert nonroot_uid.docker(["run"], problems) is None
    assert "docker could not be run (missing)" in problems[0]


def test_docker_records_a_failure_with_its_last_stderr_line() -> None:
    """A non-zero exit is a problem naming the command and the detail."""
    problems: list[str] = []
    with patch("subprocess.run", return_value=done(5, err=b"a\nwhy")):
        assert nonroot_uid.docker(["run", "x"], problems) is None
    assert "`docker run x` exited 5 (why)" in problems[0]


def test_running_uid_reads_a_non_root_uid() -> None:
    """A numeric non-zero uid is returned without a problem."""
    problems: list[str] = []
    with patch.object(nonroot_uid, "docker", return_value="65532\n"):
        assert nonroot_uid.running_uid("img", problems) == 65532
    assert problems == []


def test_running_uid_reports_each_bad_reading() -> None:
    """No output, a non-number and uid 0 are each handled."""
    problems: list[str] = []
    with patch.object(nonroot_uid, "docker", return_value=None):
        assert nonroot_uid.running_uid("img", problems) is None
    with patch.object(nonroot_uid, "docker", return_value="oops\n"):
        assert nonroot_uid.running_uid("img", problems) is None
    with patch.object(nonroot_uid, "docker", return_value="0\n"):
        assert nonroot_uid.running_uid("img", problems) == 0
    assert "'oops', which is not a uid" in problems[0]
    assert "runs as uid 0" in problems[1]
    assert len(problems) == 2


def test_declared_user_reports_an_absent_dockerfile(tmp_path: Path) -> None:
    """A missing Dockerfile is a problem.

    Args:
        tmp_path: A temporary directory.
    """
    problems: list[str] = []
    with patch.object(nonroot_uid, "DOCKERFILE", tmp_path / "Dockerfile"):
        assert nonroot_uid.declared_user(problems) is None
    assert "Dockerfile is absent" in problems[0]


def test_declared_user_reads_the_final_stage_only(tmp_path: Path) -> None:
    """A root user in an earlier stage does not count, and the last USER of the final stage wins.

    Args:
        tmp_path: A temporary directory.
    """
    dockerfile = tmp_path / "Dockerfile"
    dockerfile.write_text("FROM a\nUSER root\nFROM b\nRUN x\nUSER 1\nUSER app:grp\n", encoding="utf-8")
    problems: list[str] = []
    with patch.object(nonroot_uid, "DOCKERFILE", dockerfile):
        assert nonroot_uid.declared_user(problems) == "app:grp"
    assert problems == []


def test_declared_user_reports_no_user_and_root(tmp_path: Path) -> None:
    """A final stage with no USER, and one with root, are each reported.

    Args:
        tmp_path: A temporary directory.
    """
    dockerfile = tmp_path / "Dockerfile"
    with patch.object(nonroot_uid, "DOCKERFILE", dockerfile):
        dockerfile.write_text("FROM a\nUSER app\nFROM b\n", encoding="utf-8")
        problems: list[str] = []
        assert nonroot_uid.declared_user(problems) is None
        assert "declares no USER" in problems[0]
        dockerfile.write_text("FROM a\nUSER root:root\n", encoding="utf-8")
        problems = []
        assert nonroot_uid.declared_user(problems) == "root:root"
        assert "which is root" in problems[0]


def test_main_passes_and_reports() -> None:
    """A non-root uid and declaration print the success line."""
    with (
        patch.object(nonroot_uid, "running_uid", return_value=1000),
        patch.object(nonroot_uid, "declared_user", return_value="app"),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(nonroot_uid.main)
    assert status == 0
    assert "given:image declares USER app and runs as uid 1000" in out


def test_main_fails_on_a_problem() -> None:
    """A recorded problem fails the run."""
    with (
        patch.object(nonroot_uid, "running_uid", side_effect=lambda image, problems: problems.append("bad")),
        patch.object(nonroot_uid, "declared_user", return_value=None),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(nonroot_uid.main)
    assert status == 1
    assert "1 problem(s):\n  bad" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
