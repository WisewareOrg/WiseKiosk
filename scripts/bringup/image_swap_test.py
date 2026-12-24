"""Tests of the image-swap harness, with docker, the GitHub CLI and the shared helpers mocked."""

import sys
from pathlib import Path
from unittest.mock import patch

import mock_bringup
import pytest
from mock_bringup import done

HERE = Path(__file__).parent
common = mock_bringup.load(HERE / "common.py", "bringup_common_for_image_swap")
with patch.dict(sys.modules, {"common": common}):
    image_swap = mock_bringup.load(HERE / "image_swap.py", "image_swap_under_test")


def test_fail_prints_the_problem() -> None:
    """The problem goes to stderr, and the status is 1."""
    status, _, err = mock_bringup.capture(lambda: image_swap.fail("bad"))
    assert status == 1
    assert err == "image-swap: bad\n"


def test_download_config_runs_gh_release_download() -> None:
    """The release's configuration example is downloaded into the directory."""
    with patch("subprocess.run", return_value=done()) as run:
        image_swap.download_config("v1", Path("/dest"))
    assert run.call_args.args[0][:4] == ["gh", "release", "download", "v1"]
    assert "/dest" in run.call_args.args[0]


def test_download_config_reports_a_failed_download() -> None:
    """A non-zero exit raises."""
    with (
        patch("subprocess.run", return_value=done(1, err="no\n")),
        pytest.raises(image_swap.common.HarnessError, match=r"v1` exited 1 \(no\)"),
    ):
        image_swap.download_config("v1", Path("/dest"))


def test_start_container_mounts_the_configuration_and_returns_the_id() -> None:
    """The container runs detached with the file mounted read-only."""
    with patch("subprocess.run", return_value=done(out="id\n")) as run:
        assert image_swap.start_container("img@d", Path("/c.json")) == "id"
    assert "/c.json:/srv/kiosk/config.json:ro" in run.call_args.args[0]


def test_start_container_reports_a_failed_run() -> None:
    """A non-zero exit raises."""
    with (
        patch("subprocess.run", return_value=done(125, err="bad\n")),
        pytest.raises(image_swap.common.HarnessError, match="exited 125"),
    ):
        image_swap.start_container("img@d", Path("/c.json"))


def test_container_address_returns_the_first_line_or_raises() -> None:
    """The first line is the address; a failure or no output raises."""
    with patch("subprocess.run", return_value=done(out="127.0.0.1:9\n[::]:9\n")):
        assert image_swap.container_address("c") == "127.0.0.1:9"
    for result in (done(1, out="x", err="bad"), done(out="")):
        with (
            patch("subprocess.run", return_value=result),
            pytest.raises(image_swap.common.HarnessError, match="exited"),
        ):
            image_swap.container_address("c")


def test_resolve_version_returns_the_annotation() -> None:
    """The version annotation of the manifest is returned."""
    with patch.object(
        image_swap.common, "imagetools_inspect", return_value=({image_swap.VERSION_ANNOTATION: "1.2"}, None)
    ):
        assert image_swap.resolve_version("img@d") == "1.2"


def test_resolve_version_reports_each_failure() -> None:
    """An unresolvable manifest and a missing annotation each raise."""
    with (
        patch.object(image_swap.common, "imagetools_inspect", return_value=(None, "denied")),
        pytest.raises(image_swap.common.HarnessError, match=r"failed \(denied\)"),
    ):
        image_swap.resolve_version("img@d")
    for annotations in ({}, {image_swap.VERSION_ANNOTATION: ""}):
        with (
            patch.object(image_swap.common, "imagetools_inspect", return_value=(annotations, None)),
            pytest.raises(image_swap.common.HarnessError, match="carries no"),
        ):
            image_swap.resolve_version("img@d")


def assert_run(
    tmp_path: Path, tag: str, version: str, release_dir: str | None, start_error: Exception | None = None
) -> str:
    """Run `run_and_assert` with every docker step mocked.

    Args:
        tmp_path: A temporary directory holding the configuration example.
        tag: The release tag.
        version: The version the image reports.
        release_dir: The release directory, or None to download.
        start_error: An error starting the container raises, if any.

    Returns:
        The version `run_and_assert` returns.
    """

    def download(tag: str, directory: Path) -> None:
        """Write the configuration a download would fetch.

        Args:
            tag: The release tag.
            directory: The directory downloaded into.
        """
        (directory / "config.example.json").write_bytes(b"example")

    with (
        patch.object(image_swap, "download_config", side_effect=download) as downloaded,
        patch.object(image_swap, "start_container", return_value="c", side_effect=start_error),
        patch.object(image_swap.common, "assert_running_image"),
        patch.object(image_swap.common, "wait_healthy"),
        patch.object(image_swap.common, "healthcheck_deadline", return_value=1.0),
        patch.object(image_swap, "container_address", return_value="h:1"),
        patch.object(image_swap.common, "assert_config_served") as served,
        patch.object(image_swap, "resolve_version", return_value=version),
        patch("subprocess.run", return_value=done()) as run,
    ):
        try:
            return image_swap.run_and_assert(tag, "sha256:d", release_dir)
        finally:
            if start_error is None:
                served.assert_called_once_with("h:1", b"example")
            assert (downloaded.call_count == 1) == (release_dir is None)
            assert [call.args[0][1] for call in run.call_args_list] == (["stop", "rm"] if start_error is None else [])


def test_run_and_assert_downloads_the_previous_release_configuration(tmp_path: Path) -> None:
    """Without a release directory the configuration is downloaded, and a `v` tag is stripped.

    Args:
        tmp_path: A temporary directory.
    """
    assert assert_run(tmp_path, "v1.2", "1.2", None) == "1.2"


def test_run_and_assert_reads_the_release_directory(tmp_path: Path) -> None:
    """With a release directory its configuration example is used, and a tag without `v` is kept.

    Args:
        tmp_path: A temporary directory.
    """
    (tmp_path / "config.example.json").write_bytes(b"example")
    assert assert_run(tmp_path, "1.2", "1.2", str(tmp_path)) == "1.2"


def test_run_and_assert_reports_a_version_that_is_not_the_tag(tmp_path: Path) -> None:
    """A reported version differing from the tag raises, and the container is torn down.

    Args:
        tmp_path: A temporary directory.
    """
    with pytest.raises(image_swap.common.HarnessError, match="reports version '0.9', expected '1.2' from tag v1.2"):
        assert_run(tmp_path, "v1.2", "0.9", None)


def test_run_and_assert_tears_nothing_down_when_the_container_never_started(tmp_path: Path) -> None:
    """A failed start leaves no container to stop.

    Args:
        tmp_path: A temporary directory.
    """
    with pytest.raises(image_swap.common.HarnessError, match="no start"):
        assert_run(tmp_path, "v1", "1", None, start_error=image_swap.common.HarnessError("no start"))


def run_main(versions: list[str], error: Exception | None = None) -> tuple[object, str, str]:
    """Run `main` with `run_and_assert` mocked.

    Args:
        versions: The versions the two runs return.
        error: An error the first run raises, if any.

    Returns:
        The status, stdout and stderr.
    """
    with (
        patch.object(image_swap, "run_and_assert", side_effect=error or versions) as run,
        patch.object(sys, "argv", ["x", "v1", "sha256:a", "v2", "/rel", "sha256:b"]),
    ):
        result = mock_bringup.capture(image_swap.main)
    if error is None:
        assert run.call_args_list[1].kwargs == {"release_dir": "/rel"}
    return result


def test_main_passes_when_the_versions_differ() -> None:
    """Two differing versions print the success line."""
    status, out, _ = run_main(["1", "2"])
    assert status == 0
    assert "v1 (1) and v2 (2) each serve" in out


def test_main_fails_when_the_swap_changed_nothing() -> None:
    """Equal versions fail the run."""
    status, _, err = run_main(["1", "1"])
    assert status == 1
    assert "the swap changed nothing" in err


def test_main_reports_a_harness_error() -> None:
    """A HarnessError fails the run with its message."""
    status, _, err = run_main([], image_swap.common.HarnessError("stuck"))
    assert status == 1
    assert err == "image-swap: stuck\n"


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script, a gh that cannot run fails the run."""
    with patch.dict(sys.modules, {"common": common}), patch("subprocess.run", return_value=done(1, err="no")):
        status, _, err = mock_bringup.run_as_main(HERE / "image_swap.py", "v1", "sha256:a", "v2", "/rel", "sha256:b")
    assert status == 1
    assert "gh release download v1" in err
