"""Tests for scripts/publish/draft_release.py."""

import json
import subprocess

import pytest
from publish_mock import ProcessMock, load_script, run_script_as_main

draft = load_script("draft_release")


@pytest.fixture(autouse=True)
def _environment(monkeypatch: pytest.MonkeyPatch) -> None:
    """Set the inputs the script reads.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setenv("TAG", "v1.2.3")
    monkeypatch.setenv("PRERELEASE", "false")


def releases(*entries: dict[str, object]) -> tuple[int, str, str]:
    """Build a successful `gh api` answer.

    Args:
        *entries: The release objects listed.

    Returns:
        The mock result.
    """
    return 0, json.dumps(list(entries)), ""


def test_run_captures_text(monkeypatch: pytest.MonkeyPatch) -> None:
    """`run` captures text output.

    Args:
        monkeypatch: The fixture to patch with.
    """
    seen: dict[str, object] = {}

    def mock(cmd: list[str], **kwargs: object) -> subprocess.CompletedProcess[str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.
            **kwargs: The kwargs.

        Returns:
            The answer the mock gives.
        """
        seen.update(kwargs)
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(draft.subprocess, "run", mock)
    draft.run(["x"])
    assert seen == {"capture_output": True, "text": True}


def test_fail_prefers_stderr(capsys: pytest.CaptureFixture[str]) -> None:
    """`fail` prints stderr and exits with the command's status.

    Args:
        capsys: The output capture.
    """
    with pytest.raises(SystemExit) as exit_info:
        draft.fail(subprocess.CompletedProcess([], 4, "out", " err \n"))
    assert exit_info.value.code == 4
    assert capsys.readouterr().err == "err\n"


def test_fail_falls_back_to_stdout_and_status_one(capsys: pytest.CaptureFixture[str]) -> None:
    """With no stderr `fail` prints stdout, and a zero status exits 1.

    Args:
        capsys: The output capture.
    """
    with pytest.raises(SystemExit) as exit_info:
        draft.fail(subprocess.CompletedProcess([], 0, "out\n", ""))
    assert exit_info.value.code == 1
    assert capsys.readouterr().err == "out\n"


def test_lookup_failure_exits(monkeypatch: pytest.MonkeyPatch) -> None:
    """A failed lookup surfaces gh's own error.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(draft, "run", ProcessMock((2, "", "no auth")))
    with pytest.raises(SystemExit) as exit_info:
        draft.main()
    assert exit_info.value.code == 2


def test_lookup_not_json(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """Unparseable lookup output returns 1.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(draft, "run", ProcessMock((0, "nope", "")))
    assert draft.main() == 1
    assert "did not parse as JSON" in capsys.readouterr().err


def test_ambiguous_tag(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """Two releases on one tag return 1.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(draft, "run", ProcessMock(releases({"tag_name": "v1.2.3"}, {"tag_name": "v1.2.3"})))
    assert draft.main() == 1
    assert "more than one release" in capsys.readouterr().err


def test_creates_draft(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """An absent tag creates a draft.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    mock = ProcessMock(releases({"tag_name": "other"}), (0, "", ""))
    monkeypatch.setattr(draft, "run", mock)
    assert draft.main() == 0
    assert mock.calls[1][:4] == ["gh", "release", "create", "v1.2.3"]
    assert "--prerelease=false" in mock.calls[1]
    assert "draft release v1.2.3 created" in capsys.readouterr().out


def test_create_failure_exits(monkeypatch: pytest.MonkeyPatch) -> None:
    """A failed create surfaces gh's error.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(draft, "run", ProcessMock(releases(), (5, "", "denied")))
    with pytest.raises(SystemExit) as exit_info:
        draft.main()
    assert exit_info.value.code == 5


def test_published_release_refused(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """A published release is immutable.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(draft, "run", ProcessMock(releases({"tag_name": "v1.2.3", "draft": False})))
    assert draft.main() == 1
    assert "already published" in capsys.readouterr().err


def test_reuses_draft(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """An existing draft is edited to this run's prerelease value.

    Args:
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    mock = ProcessMock(releases({"tag_name": "v1.2.3", "draft": True}), (0, "", ""))
    monkeypatch.setattr(draft, "run", mock)
    assert draft.main() == 0
    assert mock.calls[1] == ["gh", "release", "edit", "v1.2.3", "--prerelease=false"]
    assert "reused" in capsys.readouterr().out


def test_edit_failure_exits(monkeypatch: pytest.MonkeyPatch) -> None:
    """A failed edit surfaces gh's error.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(draft, "run", ProcessMock(releases({"tag_name": "v1.2.3", "draft": True}), (6, "", "x")))
    with pytest.raises(SystemExit) as exit_info:
        draft.main()
    assert exit_info.value.code == 6


def test_main_entry(monkeypatch: pytest.MonkeyPatch) -> None:
    """Run as a script, the exit status is `main`'s.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(subprocess, "run", ProcessMock(releases(), (0, "", "")))
    with pytest.raises(SystemExit) as exit_info:
        run_script_as_main("draft_release")
    assert exit_info.value.code == 0
