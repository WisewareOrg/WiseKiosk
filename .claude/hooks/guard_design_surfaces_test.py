"""Tests for the `guard-design-surfaces.py` PreToolUse hook."""

import io
import json

import pytest

from script_mock import load_script

PATH = ".claude/hooks/guard-design-surfaces.py"


def payload(path: str) -> str:
    """Build the hook input naming one path.

    Args:
        path: The path the tool call touches.

    Returns:
        The JSON text on stdin.
    """
    return json.dumps({"tool_input": {"file_path": path}})


class TestGuardDesignSurfaces:
    """The reminder the hook adds when a tool call touches a generated or design surface."""

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
        """Load the hook and keep the patcher and the capture.

        Args:
            monkeypatch: The pytest monkeypatch.
            capsys: The captured output.
        """
        self.hook = load_script(PATH)
        self.monkeypatch = monkeypatch
        self.capsys = capsys

    def stdin(self, text: str) -> None:
        """Put text on the hook's stdin.

        Args:
            text: The text to read.
        """
        self.monkeypatch.setattr("sys.stdin", io.StringIO(text))

    @pytest.mark.parametrize(
        ("path", "needle"),
        [
            ("backend/x.gen.go", "GENERATED artifact"),
            ("frontend/src/lib/boundary/client.ts", "`just codegen`"),
            ("docs/architecture/generated/a.svg", "arch row regenerates"),
            ("docs/requirements/srs/SRS001.yml", "DESIGN/DECISION surface"),
            ("docs/decisions/0001-x.md", "DESIGN/DECISION surface"),
            ("docs/contracts/a.md", "DESIGN/DECISION surface"),
            ("boundary/openapi.yaml", "DESIGN/DECISION surface"),
            ("docs/architecture/model/a.c4", "DESIGN/DECISION surface"),
        ],
    )
    def test_reminder_names_the_surface(self, path: str, needle: str) -> None:
        """Generated and design paths each get their reminder.

        Args:
            path: The path under test.
            needle: The text the reminder must contain.
        """
        note = self.hook.reminder(path)
        assert note is not None
        assert path in note
        assert needle in note

    def test_reminder_is_silent_for_an_ordinary_path(self) -> None:
        """An ordinary path yields no reminder."""
        assert self.hook.reminder("backend/main.go") is None

    def test_main_emits_hook_output_for_a_design_surface(self) -> None:
        """A design path produces the additional-context JSON."""
        self.stdin(payload("docs/decisions/0001-x.md"))
        self.hook.main()
        out = json.loads(self.capsys.readouterr().out)
        assert out["hookSpecificOutput"]["hookEventName"] == "PreToolUse"
        assert "docs/decisions/0001-x.md" in out["hookSpecificOutput"]["additionalContext"]

    @pytest.mark.parametrize(
        "text",
        ["not json", payload("a.go"), json.dumps({"tool_input": None}), "{}"],
        ids=["parse-error", "ordinary-path", "no-input", "no-path"],
    )
    def test_main_is_silent_when_nothing_applies(self, text: str) -> None:
        """A parse error, an ordinary path and a missing path print nothing.

        Args:
            text: The text on stdin.
        """
        self.stdin(text)
        self.hook.main()
        assert self.capsys.readouterr().out == ""

    def test_run_as_a_script_reads_stdin_and_prints_the_reminder(self) -> None:
        """Running as `__main__` reads stdin and prints the reminder."""
        self.stdin(payload("boundary/openapi.yaml"))
        load_script(PATH, "__main__")
        assert "DESIGN/DECISION" in self.capsys.readouterr().out
