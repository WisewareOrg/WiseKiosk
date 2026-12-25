"""Tests for scripts/publish/draft_release.py."""

import json
import subprocess

import pytest

from script_mock import ProcessMock, load_script

PATH = "scripts/publish/draft_release.py"


def releases(*entries: dict[str, object]) -> tuple[int, str, str]:
    """Build a successful `gh api` answer.

    Args:
        *entries: The release objects listed.

    Returns:
        The mock result.
    """
    return 0, json.dumps(list(entries)), ""


class TestDraftRelease:
    """Create or reuse the draft release for one tag."""

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
        """Load the script and set the inputs it reads.

        Args:
            monkeypatch: The fixture to patch with.
            capsys: The output capture.
        """
        monkeypatch.setenv("TAG", "v1.2.3")
        monkeypatch.setenv("PRERELEASE", "false")
        self.draft = load_script(PATH)
        self.monkeypatch = monkeypatch
        self.capsys = capsys

    def answer(self, *results: tuple[int, str, str]) -> ProcessMock:
        """Replace the script's `run` with a mock answering these results.

        Args:
            *results: The (returncode, stdout, stderr) of each expected `gh` call.

        Returns:
            The mock.
        """
        mock = ProcessMock(*results)
        self.monkeypatch.setattr(self.draft, "run", mock)
        return mock

    def test_run_captures_text(self) -> None:
        """`run` asks for captured text output."""
        mock = ProcessMock((0, "", ""))
        self.monkeypatch.setattr(self.draft.subprocess, "run", mock)
        self.draft.run(["x"])
        assert mock.kwargs == [{"capture_output": True, "text": True}]

    @pytest.mark.parametrize(
        ("result", "status", "printed"),
        [
            (subprocess.CompletedProcess([], 4, "out", " err \n"), 4, "err\n"),
            (subprocess.CompletedProcess([], 0, "out\n", ""), 1, "out\n"),
        ],
        ids=["stderr-and-status", "stdout-and-status-one"],
    )
    def test_fail_prints_the_commands_own_text_and_exits(
        self, result: subprocess.CompletedProcess[str], status: int, printed: str
    ) -> None:
        """`fail` prints stderr, else stdout, and exits with the command's status, else 1.

        Args:
            result: The failed command.
            status: The exit status expected.
            printed: The text expected on stderr.
        """
        with pytest.raises(SystemExit) as exit_info:
            self.draft.fail(result)
        assert exit_info.value.code == status
        assert self.capsys.readouterr().err == printed

    @pytest.mark.parametrize(
        ("results", "status"),
        [
            ([(2, "", "no auth")], 2),
            ([releases(), (5, "", "denied")], 5),
            ([releases({"tag_name": "v1.2.3", "draft": True}), (6, "", "x")], 6),
        ],
        ids=["lookup", "create", "edit"],
    )
    def test_a_failed_gh_call_exits_with_its_status(self, results: list[tuple[int, str, str]], status: int) -> None:
        """A failed lookup, create or edit surfaces gh's own status.

        Args:
            results: The `gh` answers, the last one failing.
            status: The status the script must exit with.
        """
        self.answer(*results)
        with pytest.raises(SystemExit) as exit_info:
            self.draft.main()
        assert exit_info.value.code == status

    @pytest.mark.parametrize(
        ("results", "message"),
        [
            ([(0, "nope", "")], "did not parse as JSON"),
            ([releases({"tag_name": "v1.2.3"}, {"tag_name": "v1.2.3"})], "more than one release"),
            ([releases({"tag_name": "v1.2.3", "draft": False})], "already published"),
        ],
        ids=["lookup-not-json", "ambiguous-tag", "published-release"],
    )
    def test_main_refuses(self, results: list[tuple[int, str, str]], message: str) -> None:
        """An unparseable lookup, two releases on one tag and a published release each return 1.

        Args:
            results: The `gh` answers.
            message: What stderr must say.
        """
        self.answer(*results)
        assert self.draft.main() == 1
        assert message in self.capsys.readouterr().err

    def test_creates_a_draft_for_an_absent_tag(self) -> None:
        """An absent tag creates a draft."""
        mock = self.answer(releases({"tag_name": "other"}), (0, "", ""))
        assert self.draft.main() == 0
        assert mock.calls[1][:4] == ["gh", "release", "create", "v1.2.3"]
        assert "--prerelease=false" in mock.calls[1]
        assert "draft release v1.2.3 created" in self.capsys.readouterr().out

    def test_reuses_an_existing_draft(self) -> None:
        """An existing draft is edited to this run's prerelease value."""
        mock = self.answer(releases({"tag_name": "v1.2.3", "draft": True}), (0, "", ""))
        assert self.draft.main() == 0
        assert mock.calls[1] == ["gh", "release", "edit", "v1.2.3", "--prerelease=false"]
        assert "reused" in self.capsys.readouterr().out

    def test_run_as_a_script_exits_with_mains_status(self) -> None:
        """Run as a script, the exit status is `main`'s."""
        self.monkeypatch.setattr(subprocess, "run", ProcessMock(releases(), (0, "", "")))
        with pytest.raises(SystemExit) as exit_info:
            load_script(PATH, "__main__")
        assert exit_info.value.code == 0
