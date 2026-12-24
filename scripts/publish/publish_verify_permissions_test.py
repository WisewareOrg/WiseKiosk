"""Tests for scripts/publish/verify_permissions.py, a script that runs at import."""

from pathlib import Path

import pytest
from publish_mock import PUBLISH_DIR, run_script_as_main

GOOD = """name: publish
jobs:
  draft:
    permissions:
      contents: write
    steps:
      - run: echo ${{ secrets.TOKEN }}
  verify:
    permissions:
      contents: read  # reads only
    steps:
      - run: echo ${{ github.token }}
"""


def run_against(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, workflow: str | None) -> int:
    """Run the script with its repository root mocked to a temporary tree.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The mock repository root.
        workflow: The workflow's text, or None to write no workflow.

    Returns:
        The exit status.
    """
    if workflow is not None:
        path = tmp_path / ".github" / "workflows" / "publish.yml"
        path.parent.mkdir(parents=True)
        path.write_text(workflow, encoding="utf-8")
    monkeypatch.setattr(Path, "resolve", lambda _self: tmp_path / "scripts" / "publish" / "verify_permissions.py")
    try:
        run_script_as_main("verify_permissions")
    except SystemExit as exit_info:
        return int(exit_info.code or 0)
    return 0


def test_script_is_beside_the_tests() -> None:
    """The mock root's script path is the real script's name."""
    assert (PUBLISH_DIR / "verify_permissions.py").is_file()


def test_passes(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Exactly contents: read and no secrets reference passes.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, GOOD) == 0
    assert "permissions are exactly" in capsys.readouterr().out


def test_absent_workflow(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """No workflow file fails.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, None) == 1
    assert "is absent" in capsys.readouterr().err


def test_no_jobs_key(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A workflow without `jobs:` fails.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, "name: x\n") == 1
    assert "declares no top-level 'jobs:' key" in capsys.readouterr().err


def test_empty_jobs(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A `jobs:` with nothing under it fails.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, "jobs:\nname: x\n") == 1
    assert "declares nothing under it" in capsys.readouterr().err


def test_no_verify_job(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A workflow without the `verify` job fails.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, "jobs:\n  draft:\n    runs-on: x\n") == 1
    assert "no 'verify' job was found" in capsys.readouterr().err


def test_no_permissions_block(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A `verify` job without `permissions:` fails.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    assert run_against(monkeypatch, tmp_path, "jobs:\n  verify:\n    runs-on: x\n") == 1
    assert "declares no 'permissions:' block" in capsys.readouterr().err


def test_wrong_permissions_and_secrets(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """Extra grants and a `secrets.` reference both fail.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    workflow = """jobs:
  verify:
    permissions:
      contents: "read"
      packages: write
    steps:
      - run: echo ${{ secrets.TOKEN }}
"""
    assert run_against(monkeypatch, tmp_path, workflow) == 1
    err = capsys.readouterr().err
    assert "2 problem(s)" in err
    assert "expected exactly" in err
    assert "references 'secrets.'" in err


def test_scalar_without_value_or_quotes() -> None:
    """The parsing helpers handle a missing value."""
    import runpy

    namespace = runpy.run_path(str(PUBLISH_DIR / "verify_permissions.py"), run_name="not_main")
    assert namespace["scalar"](None) == ""
    assert namespace["scalar"]("'read'") == "read"
    assert namespace["scalar"]("'") == "'"
