"""Tests of the layer secret scan, with docker mocked and archives built in memory."""

import io
import re
import sys
import tarfile
from collections.abc import Callable
from pathlib import Path
from typing import IO
from unittest.mock import MagicMock, patch

import layer_secret_scan
import mock_docker
import pytest
from mock_docker import done

SCRIPT = Path(layer_secret_scan.__file__)
COMPILED = [(1, "AKIA[A-Z0-9]{16}", re.compile("AKIA[A-Z0-9]{16}"))]


# Built in two parts so the file itself holds no key-shaped literal.
KEY_SHAPED = "AKIA" + "ABCDEFGHIJKLMNOP"
KEY_SHAPED_ZERO = "AKIA" + "0123456789ABCDEF"


def tar_bytes(files: dict[str, bytes], directory: str | None = None) -> bytes:
    """Build a tar archive in memory.

    Args:
        files: Each regular member's name and contents.
        directory: The name of a directory member to add, if any.

    Returns:
        The archive's bytes.
    """
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w") as archive:
        if directory is not None:
            folder = tarfile.TarInfo(directory)
            folder.type = tarfile.DIRTYPE
            archive.addfile(folder)
        for name, data in files.items():
            member = tarfile.TarInfo(name)
            member.size = len(data)
            archive.addfile(member, io.BytesIO(data))
    return buffer.getvalue()


def saved_image(layer: bytes | None) -> bytes:
    """Build a saved-image archive holding a layer, a configuration blob and a directory.

    Args:
        layer: The layer archive's bytes, or None for an image with no layer.

    Returns:
        The saved image's bytes.
    """
    blobs = {"config.json": b'{"Env": []}'}
    if layer is not None:
        blobs["layer.tar"] = layer
    return tar_bytes(blobs, directory="blobs")


def test_fail_prints_each_problem() -> None:
    """The count and every problem go to stderr, and the status is 1."""
    status, _, err = mock_docker.capture(lambda: layer_secret_scan.fail(["a", "b"]))
    assert status == 1
    assert err == "2 problem(s):\n  a\n  b\n"


def test_docker_returns_stdout_and_tolerates_a_file_sink() -> None:
    """A zero exit returns stdout, or an empty string when it went to a file."""
    with patch("subprocess.run", return_value=done(out=b"abc")):
        assert layer_secret_scan.docker("ps") == "abc"
    with patch("subprocess.run", return_value=subprocess_without_stdout()):
        assert layer_secret_scan.docker("save") == ""


def subprocess_without_stdout() -> MagicMock:
    """Build a finished command whose stdout went to a file.

    Returns:
        The mock result.
    """
    finished = MagicMock()
    finished.returncode = 0
    finished.stdout = None
    return finished


def test_docker_reports_a_command_that_cannot_run() -> None:
    """An OSError becomes a DockerError."""
    with (
        patch("subprocess.run", side_effect=OSError("missing")),
        pytest.raises(layer_secret_scan.DockerError, match="missing"),
    ):
        layer_secret_scan.docker("ps")


def test_docker_reports_a_failure_with_its_last_stderr_line() -> None:
    """A non-zero exit is reported with the last line of stderr."""
    with (
        patch("subprocess.run", return_value=done(3, err=b"first\nlast")),
        pytest.raises(layer_secret_scan.DockerError, match=r"exited 3 \(last\)"),
    ):
        layer_secret_scan.docker("ps")


def test_patterns_compiles_the_enumeration(tmp_path: Path) -> None:
    """Comments and blank lines are skipped and each pattern keeps its line number.

    Args:
        tmp_path: A temporary directory.
    """
    path = tmp_path / "secret-patterns.txt"
    path.write_text("# note\n\nAKIA[0-9]+\n", encoding="utf-8")
    problems: list[str] = []
    with patch.object(layer_secret_scan, "PATTERNS", path):
        compiled = layer_secret_scan.patterns(problems)
    assert [(number, source) for number, source, _ in compiled] == [(3, "AKIA[0-9]+")]
    assert problems == []


def test_patterns_reports_an_absent_file_a_bad_pattern_and_an_empty_enumeration(tmp_path: Path) -> None:
    """Each way the enumeration fails to judge is a problem.

    Args:
        tmp_path: A temporary directory.
    """
    path = tmp_path / "secret-patterns.txt"
    with patch.object(layer_secret_scan, "PATTERNS", path):
        problems: list[str] = []
        assert layer_secret_scan.patterns(problems) == []
        assert "is absent" in problems[0]
        path.write_text("(\n", encoding="utf-8")
        problems = []
        assert layer_secret_scan.patterns(problems) == []
        assert "secret-patterns.txt:1 does not compile" in problems[0]
        assert "declares no pattern" in problems[1]


def test_read_member_returns_contents_or_raises() -> None:
    """A regular member's bytes are returned; a member with no file object raises."""
    with tarfile.open(fileobj=io.BytesIO(tar_bytes({"f": b"data"}))) as archive:
        assert layer_secret_scan.read_member(archive, archive.getmember("f")) == b"data"
    unreadable = MagicMock()
    unreadable.extractfile.return_value = None
    member = MagicMock()
    member.name = "odd"
    with pytest.raises(ValueError, match="odd has no readable contents"):
        layer_secret_scan.read_member(unreadable, member)


def test_contents_reads_layers_member_by_member_and_other_blobs_whole(tmp_path: Path) -> None:
    """A layer is opened, a non-tar blob is read as itself, and directories are skipped.

    Args:
        tmp_path: A temporary directory.
    """
    layer = tar_bytes({"etc/x": b"inner"}, directory="etc")
    archive = tmp_path / "image.tar"
    archive.write_bytes(saved_image(layer))
    layers, blobs = layer_secret_scan.contents(archive)
    assert layers == 1
    assert sorted(blobs) == [("config.json", b'{"Env": []}'), ("layer.tar!etc/x", b"inner")]


def write_archive(data: bytes) -> Callable[..., str]:
    """Build a mock `docker save` that writes an archive to the sink it is handed.

    Args:
        data: The archive's bytes.

    Returns:
        A function with `docker`'s signature.
    """

    def save(*arguments: str, stdout: IO[bytes]) -> str:
        """Write the archive to the sink.

        Args:
            *arguments: The docker arguments.
            stdout: The open sink.

        Returns:
            An empty string.
        """
        assert arguments[0] == "save"
        stdout.write(data)
        return ""

    return save


def test_scan_reports_matches_with_their_location() -> None:
    """A secret in a layer member is found with its location, pattern and value."""
    layer = tar_bytes({"etc/key": f"x {KEY_SHAPED} y".encode()})
    problems: list[str] = []
    with patch.object(layer_secret_scan, "docker", side_effect=write_archive(saved_image(layer))):
        layers, count, findings = layer_secret_scan.scan("img", COMPILED, problems)
    assert (layers, count, problems) == (1, 2, [])
    assert findings == [("layer.tar!etc/key", 1, "AKIA[A-Z0-9]{16}", KEY_SHAPED)]


def test_scan_reports_an_image_with_no_layer() -> None:
    """An archive with no openable layer judged nothing."""
    problems: list[str] = []
    with patch.object(layer_secret_scan, "docker", side_effect=write_archive(saved_image(None))):
        layers, _, findings = layer_secret_scan.scan("img", COMPILED, problems)
    assert layers == 0
    assert findings == []
    assert "this read no layer" in problems[0]


def test_redacted_does_not_reproduce_the_value() -> None:
    """Only the length is described."""
    assert layer_secret_scan.redacted("abcd") == "4 chars, value not reproduced"


def test_check_canary_accepts_a_reported_canary() -> None:
    """The generated canary found in the scan is no problem, and the throwaway image is removed."""
    problems: list[str] = []

    def found(image: str, compiled: object, problems: list[str]) -> tuple[int, int, list[tuple[str, int, str, str]]]:
        """Report the canary the build wrote into its context.

        Args:
            image: The image scanned.
            compiled: The compiled patterns.
            problems: The problem list.

        Returns:
            A scan result holding the canary.
        """
        return 1, 1, [("w", 1, "s", canary_holder[0])]

    canary_holder: list[str] = []

    def build(*arguments: str) -> str:
        """Record the canary the context directory holds.

        Args:
            *arguments: The docker arguments.

        Returns:
            An empty string.
        """
        if arguments[0] == "build":
            canary_holder.append((Path(arguments[-1]) / "planted").read_text(encoding="utf-8").strip())
        return ""

    with (
        patch.object(layer_secret_scan, "docker", side_effect=build) as docker,
        patch.object(layer_secret_scan, "scan", side_effect=found),
    ):
        canary = layer_secret_scan.check_canary("img", COMPILED, problems)
    assert canary == canary_holder[0]
    assert problems == []
    assert docker.call_args.args == ("image", "rm", "--force", layer_secret_scan.CANARY_IMAGE)


def test_check_canary_reports_a_missed_canary_and_survives_a_failed_removal() -> None:
    """A canary the scan did not report is a problem, and a removal failure does not replace it."""
    problems: list[str] = []

    def docker(*arguments: str) -> str:
        """Succeed at the build and fail at the removal.

        Args:
            *arguments: The docker arguments.

        Returns:
            An empty string for the build.

        Raises:
            DockerError: For the removal.
        """
        if arguments[0] == "image":
            raise layer_secret_scan.DockerError("gone")
        return ""

    with (
        patch.object(layer_secret_scan, "docker", side_effect=docker),
        patch.object(layer_secret_scan, "scan", return_value=(1, 1, [])),
    ):
        layer_secret_scan.check_canary("img", COMPILED, problems)
    assert "was not reported" in problems[0]


def test_main_reports_a_pattern_problem() -> None:
    """Problems reading the enumeration fail before any image is touched."""
    with (
        patch.object(layer_secret_scan, "patterns", side_effect=lambda problems: problems.append("no file") or []),
        patch.object(layer_secret_scan, "scan") as scan,
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(layer_secret_scan.main)
    assert status == 1
    assert "no file" in err
    scan.assert_not_called()


def test_main_passes_and_reports() -> None:
    """A clean scan with a reported canary prints the success line."""
    with (
        patch.object(layer_secret_scan, "patterns", return_value=COMPILED),
        patch.object(layer_secret_scan, "scan", return_value=(2, 5, [])),
        patch.object(layer_secret_scan, "check_canary", return_value=KEY_SHAPED_ZERO),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(layer_secret_scan.main)
    assert status == 0
    assert "1 pattern(s) over 5 file(s) in 2 layer(s) of given:image: no match" in out


def test_main_reports_a_finding_without_reproducing_it() -> None:
    """A match is reported by location and length, never by value."""
    findings = [("w", 4, "src", "SECRETVALUE")]
    with (
        patch.object(layer_secret_scan, "patterns", return_value=COMPILED),
        patch.object(layer_secret_scan, "scan", return_value=(1, 1, findings)),
        patch.object(layer_secret_scan, "check_canary", return_value="c"),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(layer_secret_scan.main)
    assert status == 1
    assert "w matches secret-patterns.txt:4 (src): 11 chars, value not reproduced" in err
    assert "SECRETVALUE" not in err


def test_main_reports_a_docker_failure() -> None:
    """A DockerError becomes a problem that judged no image."""
    with (
        patch.object(layer_secret_scan, "patterns", return_value=COMPILED),
        patch.object(layer_secret_scan, "scan", side_effect=layer_secret_scan.DockerError("down")),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(layer_secret_scan.main)
    assert status == 1
    assert "down — this judged no image" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script over the committed enumeration, a docker that cannot run fails the run."""
    with patch("subprocess.run", side_effect=OSError("none")):
        status, _, err = mock_docker.run_as_main(SCRIPT)
    assert status == 1
    assert "docker could not be run" in err
