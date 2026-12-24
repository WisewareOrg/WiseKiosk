"""Tests of the deployment-content harness, with docker mocked and the export built in memory."""

import io
import json
import sys
import tarfile
from collections.abc import Callable
from contextlib import AbstractContextManager
from pathlib import Path
from typing import IO
from unittest.mock import MagicMock, patch

import mock_docker
import no_deployment_content as subject
import pytest
from mock_docker import done

SCRIPT = Path(subject.__file__)


def export_of(names: list[str]) -> Callable[..., str]:
    """Build a mock docker that answers `create`, writes an export of the names, and accepts `rm`.

    Args:
        names: The member names of the export.

    Returns:
        A function with `docker`'s signature.
    """

    def docker(*arguments: str, stdout: IO[bytes] | None = None) -> str:
        """Answer one docker command.

        Args:
            *arguments: The docker arguments.
            stdout: The sink an export is written to.

        Returns:
            The container id for `create`, otherwise an empty string.
        """
        if arguments[0] == "create":
            return "c\n"
        if arguments[0] == "export" and stdout is not None:
            with tarfile.open(fileobj=stdout, mode="w") as archive:
                for name in names:
                    archive.addfile(tarfile.TarInfo(name), io.BytesIO(b""))
        return ""

    return docker


def test_fail_prints_each_problem() -> None:
    """The count and every problem go to stderr, and the status is 1."""
    status, _, err = mock_docker.capture(lambda: subject.fail(["a", "b"]))
    assert status == 1
    assert err == "2 problem(s):\n  a\n  b\n"


def test_docker_returns_stdout() -> None:
    """A zero exit returns stdout, and an absent stdout reads as empty."""
    with patch("subprocess.run", return_value=done(out=b"abc")):
        assert subject.docker("ps") == "abc"
    with patch("subprocess.run", return_value=done(out=b"")):
        assert subject.docker("ps") == ""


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


def test_exported_lists_names_without_a_leading_dot_slash(tmp_path: Path) -> None:
    """Bare and relative names are listed alike and a dotfile keeps its dot.

    Args:
        tmp_path: A temporary directory.
    """
    with patch.object(subject, "docker", side_effect=export_of(["./srv/kiosk/index.html", "bin", ".dot"])):
        assert subject.exported("img", str(tmp_path)) == ["srv/kiosk/index.html", "bin", ".dot"]


def test_exported_removes_the_container_when_the_export_fails(tmp_path: Path) -> None:
    """The container is removed even when the export raises.

    Args:
        tmp_path: A temporary directory.
    """
    calls: list[str] = []

    def docker(*arguments: str, stdout: IO[bytes] | None = None) -> str:
        """Fail the export and record the commands.

        Args:
            *arguments: The docker arguments.
            stdout: The sink an export is written to.

        Returns:
            The container id for `create`.

        Raises:
            DockerError: For `export`.
        """
        calls.append(arguments[0])
        if arguments[0] == "export":
            raise subject.DockerError("boom")
        return "c\n"

    with patch.object(subject, "docker", side_effect=docker), pytest.raises(subject.DockerError):
        subject.exported("img", str(tmp_path))
    assert calls == ["create", "export", "rm"]


def test_check_filesystem_accepts_a_served_tree_without_a_config() -> None:
    """A served tree with nothing at the configuration path is clean."""
    problems: list[str] = []
    with patch.object(subject, "exported", return_value=["srv/kiosk/index.html", "bin"]):
        assert subject.check_filesystem("img", problems) == 2
    assert problems == []


def test_check_filesystem_reports_an_empty_tree_and_a_baked_config() -> None:
    """An export with no served tree, and one carrying the config, are each reported."""
    problems: list[str] = []
    with patch.object(subject, "exported", return_value=["bin"]):
        subject.check_filesystem("img", problems)
    assert "holds nothing under /srv/kiosk/" in problems[0]
    problems = []
    with patch.object(subject, "exported", return_value=["srv/kiosk/config.json"]):
        subject.check_filesystem("img", problems)
    assert "/srv/kiosk/config.json exists in the image" in problems[0]


def write_schema(path: Path, schema: object) -> None:
    """Write a schema file.

    Args:
        path: The schema's path.
        schema: The value to write as JSON.
    """
    path.write_text(json.dumps(schema), encoding="utf-8")


def test_declared_names_collects_every_depth_and_folds_case(tmp_path: Path) -> None:
    """Property names at any depth, inside lists too, are keyed by their folded spelling.

    Args:
        tmp_path: A temporary directory.
    """
    schema = tmp_path / "schema.json"
    write_schema(
        schema,
        {"properties": {"edge_band": {"properties": {"Inner": {}}}}, "oneOf": [{"properties": {"x": 1}}, 3], "k": "v"},
    )
    problems: list[str] = []
    with patch.object(subject, "SCHEMA", schema), patch.object(subject, "ROOT", tmp_path):
        names = subject.declared_names(problems)
    assert names == {"edge_band": "edge_band", "inner": "Inner", "x": "x"}
    assert problems == []


def test_declared_names_ignores_a_properties_key_that_is_not_a_mapping(tmp_path: Path) -> None:
    """A non-mapping `properties` declares nothing, and an empty result is reported.

    Args:
        tmp_path: A temporary directory.
    """
    schema = tmp_path / "schema.json"
    write_schema(schema, {"properties": [1]})
    problems: list[str] = []
    with patch.object(subject, "SCHEMA", schema), patch.object(subject, "ROOT", tmp_path):
        assert subject.declared_names(problems) == {}
    assert "declares no property" in problems[0]


def test_declared_names_reports_an_unreadable_schema(tmp_path: Path) -> None:
    """A missing or malformed schema is reported and ranges over nothing.

    Args:
        tmp_path: A temporary directory.
    """
    schema = tmp_path / "schema.json"
    with patch.object(subject, "SCHEMA", schema), patch.object(subject, "ROOT", tmp_path):
        problems: list[str] = []
        assert subject.declared_names(problems) == {}
        assert "could not be read as a schema" in problems[0]
        schema.write_text("{", encoding="utf-8")
        problems = []
        assert subject.declared_names(problems) == {}
        assert "could not be read as a schema" in problems[0]


def inspected(config: object) -> AbstractContextManager[MagicMock]:
    """Build a mock `docker image inspect` answering with a configuration.

    Args:
        config: The configuration to answer with.

    Returns:
        The patch of `subject.docker`.
    """
    return patch.object(subject, "docker", return_value=json.dumps(config))


def test_check_environment_accepts_a_clean_environment() -> None:
    """Variables that name nothing a deployment supplies are no problem."""
    problems: list[str] = []
    with inspected({"Env": ["PATH=/bin", "PORT=8080"]}):
        assert subject.check_environment("img", {"edge_band": "edge_band"}, problems) == ["PATH=/bin", "PORT=8080"]
    assert problems == []


def test_check_environment_reports_each_kind_of_deployment_content() -> None:
    """A secret-file variable, a declared name and a configuration file value are each reported."""
    problems: list[str] = []
    with inspected({"Env": ["KEY_FILE=/run/x", "EDGE_BAND=1", "WHERE=/srv/config.json"]}):
        subject.check_environment("img", {"edge_band": "edge_band"}, problems)
    assert "carries KEY_FILE, which names a secret's file" in problems[0]
    assert "carries EDGE_BAND, which the configuration schema declares as edge_band" in problems[1]
    assert "names the configuration file" in problems[2]
    assert len(problems) == 3


def test_check_environment_reports_a_missing_configuration_and_no_environment() -> None:
    """An empty or non-mapping configuration judged nothing; a configuration with no Env is clean."""
    for config in ({}, None):
        problems: list[str] = []
        with inspected(config):
            assert subject.check_environment("img", {}, problems) == []
        assert "inspected to no image configuration" in problems[0]
    problems = []
    with inspected({"Env": None}):
        assert subject.check_environment("img", {}, problems) == []
    assert problems == []


def test_main_passes_and_reports() -> None:
    """A clean filesystem and environment print the success line."""
    with (
        patch.object(subject, "declared_names", return_value={"a": "a"}),
        patch.object(subject, "check_filesystem", return_value=7),
        patch.object(subject, "check_environment", return_value=["E=1"]),
        patch.object(sys, "argv", ["x", "given:image"]),
    ):
        status, out, _ = mock_docker.capture(subject.main)
    assert status == 0
    assert "7 exported path(s) and 1 environment entr(ies) in given:image" in out
    assert "no _FILE variable" in out


def test_main_fails_on_a_problem() -> None:
    """A recorded problem fails the run."""
    with (
        patch.object(subject, "declared_names", side_effect=lambda problems: problems.append("bad") or {}),
        patch.object(subject, "check_filesystem", return_value=1),
        patch.object(subject, "check_environment", return_value=[]),
        patch.object(sys, "argv", ["x"]),
    ):
        status, _, err = mock_docker.capture(subject.main)
    assert status == 1
    assert "1 problem(s):\n  bad" in err


def test_main_reports_a_docker_failure() -> None:
    """A DockerError becomes a problem that judged no image."""
    with (
        patch.object(subject, "declared_names", return_value={}),
        patch.object(subject, "check_filesystem", side_effect=subject.DockerError("down")),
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
