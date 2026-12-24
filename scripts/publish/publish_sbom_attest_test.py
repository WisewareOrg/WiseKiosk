"""Tests for scripts/publish/sbom_attest.py."""

import subprocess

import pytest
from publish_mock import ProcessMock, load_script, run_script_as_main

sbom = load_script("sbom_attest")

CHILDREN = [
    {"digest": "sha256:a", "platform": "linux/amd64"},
    {"digest": "sha256:b", "platform": "linux/arm64"},
]


@pytest.fixture(autouse=True)
def _environment(monkeypatch: pytest.MonkeyPatch) -> None:
    """Set the inputs the script reads.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setenv("REF", "ghcr.io/o/r")
    monkeypatch.setenv("DIGEST", "sha256:d")


def test_run_passes_on_success(monkeypatch: pytest.MonkeyPatch) -> None:
    """A zero exit returns quietly.

    Args:
        monkeypatch: The fixture to patch with.
    """
    mock = ProcessMock((0, "", ""))
    monkeypatch.setattr(sbom.subprocess, "run", mock)
    sbom.run(["syft"])
    assert mock.calls == [["syft"]]


def test_run_exits_on_failure(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """A non-zero exit prints the command and exits 1.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(sbom.subprocess, "run", ProcessMock((7, "", "")))
    with pytest.raises(SystemExit) as exit_info:
        sbom.run(["syft", "scan"])
    assert exit_info.value.code == 1
    assert "command failed (7): syft scan" in capsys.readouterr().err


def test_read_error(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """An unreadable index returns 1.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """

    def read(_ref: str, _digest: str) -> list[dict[str, str]]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            _digest: The digest.

        Returns:
            The answer the mock gives.
        """
        raise sbom.CheckError("unreadable")

    monkeypatch.setattr(sbom, "read_children", read)
    assert sbom.main() == 1
    assert "sbom_attest: unreadable" in capsys.readouterr().err


def test_no_children(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """An index with no child returns 1.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(sbom, "read_children", lambda _ref, _digest: [])
    assert sbom.main() == 1
    assert "names no platform child" in capsys.readouterr().err


def test_attests_each_child(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """Each child is scanned then attested.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    mock = ProcessMock(*[(0, "", "")] * 4)
    monkeypatch.setattr(sbom, "read_children", lambda _ref, _digest: CHILDREN)
    monkeypatch.setattr(sbom.subprocess, "run", mock)
    assert sbom.main() == 0
    assert [call[0:2] for call in mock.calls] == [
        ["syft", "scan"],
        ["cosign", "attest"],
        ["syft", "scan"],
        ["cosign", "attest"],
    ]
    assert "spdx-json=sbom-arm64.spdx.json" in mock.calls[2]
    assert "attested 2 platform child(ren): linux/amd64, linux/arm64" in capsys.readouterr().out


def test_main_entry(monkeypatch: pytest.MonkeyPatch) -> None:
    """Run as a script, the exit status is `main`'s.

    Args:
        monkeypatch: The fixture to patch with.
    """
    manifest = '{"manifests": [{"digest": "sha256:a", "platform": {"os": "linux", "architecture": "amd64"}}]}'
    mock = ProcessMock((0, manifest, ""), (0, "", ""), (0, "", ""))
    monkeypatch.setattr(subprocess, "run", mock)
    with pytest.raises(SystemExit) as exit_info:
        run_script_as_main("sbom_attest")
    assert exit_info.value.code == 0
