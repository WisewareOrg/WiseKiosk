"""Tests of the bring-up harness, with docker, the shell and the shared helpers mocked."""

import sys
from pathlib import Path
from unittest.mock import patch

import mock_bringup
import pytest
from mock_bringup import done

HERE = Path(__file__).parent
common = mock_bringup.load(HERE / "common.py", "bringup_common_for_bring_up")
with patch.dict(sys.modules, {"common": common}):
    bring_up = mock_bringup.load(HERE / "bring_up.py", "bring_up_under_test")

DOC = "# T\n```sh\nignored\n```\n## Bring-up\ntext\n```python\nx\n```\n```sh\nfirst\nsecond\n```\n```sh\nlater\n```\n"


def write(tmp_path: Path, text: str) -> Path:
    """Write a deployment document.

    Args:
        tmp_path: The directory to write in.
        text: The document's text.

    Returns:
        The document's path.
    """
    path = tmp_path / "DEPLOYMENT.md"
    path.write_text(text, encoding="utf-8")
    return path


def test_fail_prints_the_problem() -> None:
    """The problem goes to stderr, and the status is 1."""
    status, _, err = mock_bringup.capture(lambda: bring_up.fail("bad"))
    assert status == 1
    assert err == "bring-up: bad\n"


def test_extract_block_returns_the_first_sh_fence_after_the_heading(tmp_path: Path) -> None:
    """Fences before the heading and later ones are not the procedure.

    Args:
        tmp_path: A temporary directory.
    """
    assert bring_up.extract_block(write(tmp_path, DOC)) == ["first", "second"]


def test_extract_block_reports_each_missing_part(tmp_path: Path) -> None:
    """No heading, no fence and an unclosed fence each raise.

    Args:
        tmp_path: A temporary directory.
    """
    for text, expected in (
        ("nothing\n", "no '## Bring-up' heading"),
        ("## Bring-up\n```python\nx\n```\n", "no 'sh' fence"),
        ("## Bring-up\n```sh\nx\n", "never closes"),
    ):
        with pytest.raises(bring_up.common.HarnessError, match=expected):
            bring_up.extract_block(write(tmp_path, text))


def test_run_block_runs_each_line_in_the_directory() -> None:
    """Every line runs through `sh -c` with the directory and the environment."""
    with patch("subprocess.run", return_value=done()) as run:
        bring_up.run_block(["one", "two"], Path("/rel"), {"A": "1"})
    assert [call.args[0] for call in run.call_args_list] == [["sh", "-c", "one"], ["sh", "-c", "two"]]
    assert run.call_args.kwargs == {"cwd": Path("/rel"), "env": {"A": "1"}}


def test_run_block_reports_a_failing_line() -> None:
    """A non-zero exit raises, naming the line."""
    with (
        patch("subprocess.run", return_value=done(4)),
        pytest.raises(bring_up.common.HarnessError, match="`one` exited 4"),
    ):
        bring_up.run_block(["one"], Path("/rel"), {})


def test_compose_runs_docker_compose_in_the_directory() -> None:
    """The arguments follow `docker compose`, run where the compose file is."""
    with patch("subprocess.run", return_value=done()) as run:
        bring_up.compose("ps", directory=Path("/rel"))
    assert run.call_args.args[0] == ["docker", "compose", "ps"]
    assert run.call_args.kwargs["cwd"] == Path("/rel")


def test_compose_container_returns_the_first_id_or_raises() -> None:
    """The first line is the id; a failure or no output raises."""
    with patch.object(bring_up, "compose", return_value=done(out="id1\nid2\n")):
        assert bring_up.compose_container(Path("/rel")) == "id1"
    for result in (done(1, out="id", err="bad"), done(out="")):
        with (
            patch.object(bring_up, "compose", return_value=result),
            pytest.raises(bring_up.common.HarnessError, match="found no container"),
        ):
            bring_up.compose_container(Path("/rel"))


def test_compose_address_returns_the_first_line_or_raises() -> None:
    """The first line is the address; a failure or no output raises."""
    with patch.object(bring_up, "compose", return_value=done(out="127.0.0.1:9\n[::]:9\n")):
        assert bring_up.compose_address(Path("/rel")) == "127.0.0.1:9"
    for result in (done(1, out="x", err="bad"), done(out="\n")):
        with (
            patch.object(bring_up, "compose", return_value=result),
            pytest.raises(bring_up.common.HarnessError, match="exited"),
        ):
            bring_up.compose_address(Path("/rel"))


def run_main(tmp_path: Path, error: Exception | None = None) -> tuple[object, str, str]:
    """Run `main` over a release directory with every step mocked.

    Args:
        tmp_path: A temporary directory standing for the release.
        error: An error the block's run raises, if any.

    Returns:
        The status, stdout and stderr.
    """
    (tmp_path / "config.example.json").write_bytes(b"example")
    doc = write(tmp_path, DOC)
    with (
        patch.object(bring_up, "run_block", side_effect=error) as block,
        patch.object(bring_up, "compose_container", return_value="c"),
        patch.object(bring_up, "compose_address", return_value="h:1"),
        patch.object(bring_up.common, "assert_running_image") as running,
        patch.object(bring_up.common, "wait_healthy") as healthy,
        patch.object(bring_up.common, "healthcheck_deadline", return_value=5.0),
        patch.object(bring_up.common, "assert_config_served") as served,
        patch.object(sys, "argv", ["x", "--doc", str(doc), str(tmp_path), "sha256:d"]),
    ):
        result = mock_bringup.capture(bring_up.main)
    if error is None:
        assert block.call_args.args[0] == ["first", "second"]
        assert block.call_args.args[2]["WISEKIOSK_IMAGE"] == f"{bring_up.common.IMAGE}@sha256:d"
        running.assert_called_once()
        healthy.assert_called_once_with("c", 5.0)
        served.assert_called_once_with("h:1", b"example")
    return result


def test_main_runs_the_procedure_and_asserts_serving(tmp_path: Path) -> None:
    """A passing procedure prints the success line.

    Args:
        tmp_path: A temporary directory.
    """
    status, out, _ = run_main(tmp_path)
    assert status == 0
    assert "at sha256:d reaches a serving deployment" in out


def test_main_reports_a_harness_error(tmp_path: Path) -> None:
    """A HarnessError fails the run with its message.

    Args:
        tmp_path: A temporary directory.
    """
    status, _, err = run_main(tmp_path, bring_up.common.HarnessError("stuck"))
    assert status == 1
    assert err == "bring-up: stuck\n"


def test_entry_point_exits_with_the_status_of_main(tmp_path: Path) -> None:
    """Run as a script with a document that has no heading, the run fails.

    Args:
        tmp_path: A temporary directory.
    """
    doc = write(tmp_path, "nothing\n")
    with patch.dict(sys.modules, {"common": common}):
        status, _, err = mock_bringup.run_as_main(HERE / "bring_up.py", "--doc", str(doc), str(tmp_path), "sha256:d")
    assert status == 1
    assert "no '## Bring-up' heading" in err
