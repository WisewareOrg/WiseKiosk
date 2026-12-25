"""Tests for scripts/publish/sbom_attest.py."""

import subprocess
from unittest.mock import Mock

import pytest

from script_mock import ProcessMock, load_script

PATH = "scripts/publish/sbom_attest.py"
CHILDREN = [
    {"digest": "sha256:a", "platform": "linux/amd64"},
    {"digest": "sha256:b", "platform": "linux/arm64"},
]


class TestSbomAttest:
    """Generate and attest one SBOM per platform child of a pushed index."""

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
        """Load the script and set the inputs it reads.

        Args:
            monkeypatch: The fixture to patch with.
            capsys: The output capture.
        """
        monkeypatch.setenv("REF", "ghcr.io/o/r")
        monkeypatch.setenv("DIGEST", "sha256:d")
        self.sbom = load_script(PATH)
        self.monkeypatch = monkeypatch
        self.capsys = capsys

    def test_run_passes_a_zero_exit_quietly(self) -> None:
        """A zero exit returns."""
        mock = ProcessMock((0, "", ""))
        self.monkeypatch.setattr(self.sbom.subprocess, "run", mock)
        self.sbom.run(["syft"])
        assert mock.calls == [["syft"]]

    def test_run_exits_one_on_a_failed_command(self) -> None:
        """A non-zero exit prints the command and exits 1."""
        self.monkeypatch.setattr(self.sbom.subprocess, "run", ProcessMock((7, "", "")))
        with pytest.raises(SystemExit) as exit_info:
            self.sbom.run(["syft", "scan"])
        assert exit_info.value.code == 1
        assert "command failed (7): syft scan" in self.capsys.readouterr().err

    def test_an_unreadable_index_returns_one(self) -> None:
        """A failed read of the index reports its error."""
        self.monkeypatch.setattr(self.sbom, "read_children", Mock(side_effect=self.sbom.CheckError("unreadable")))
        assert self.sbom.main() == 1
        assert "sbom_attest: unreadable" in self.capsys.readouterr().err

    def test_an_index_with_no_child_returns_one(self) -> None:
        """An index naming no platform child is refused."""
        self.monkeypatch.setattr(self.sbom, "read_children", lambda _ref, _digest: [])
        assert self.sbom.main() == 1
        assert "names no platform child" in self.capsys.readouterr().err

    def test_each_child_is_scanned_then_attested(self) -> None:
        """Each child is scanned then attested."""
        mock = ProcessMock(*[(0, "", "")] * 4)
        self.monkeypatch.setattr(self.sbom, "read_children", lambda _ref, _digest: CHILDREN)
        self.monkeypatch.setattr(self.sbom.subprocess, "run", mock)
        assert self.sbom.main() == 0
        assert [call[0:2] for call in mock.calls] == [
            ["syft", "scan"],
            ["cosign", "attest"],
            ["syft", "scan"],
            ["cosign", "attest"],
        ]
        assert "spdx-json=sbom-arm64.spdx.json" in mock.calls[2]
        assert "attested 2 platform child(ren): linux/amd64, linux/arm64" in self.capsys.readouterr().out

    def test_run_as_a_script_exits_with_mains_status(self) -> None:
        """Run as a script, the exit status is `main`'s."""
        manifest = '{"manifests": [{"digest": "sha256:a", "platform": {"os": "linux", "architecture": "amd64"}}]}'
        self.monkeypatch.setattr(subprocess, "run", ProcessMock((0, manifest, ""), (0, "", ""), (0, "", "")))
        with pytest.raises(SystemExit) as exit_info:
            load_script(PATH, "__main__")
        assert exit_info.value.code == 0
