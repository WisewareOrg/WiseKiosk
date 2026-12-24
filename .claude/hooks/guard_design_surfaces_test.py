"""Tests for the `guard-design-surfaces.py` PreToolUse hook."""

import importlib.util
import io
import json
import runpy
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "guard-design-surfaces.py"


@pytest.fixture
def mod() -> ModuleType:
    """The hook imported by path.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("guard_design_surfaces", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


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
def test_reminder_names_the_surface(mod: ModuleType, path: str, needle: str) -> None:
    """Generated and design paths each get their reminder.

    Args:
        mod: The script module under test.
        path: The path under test.
        needle: The text the reminder must contain.
    """
    note = mod.reminder(path)
    assert note is not None
    assert path in note
    assert needle in note


def test_reminder_is_silent_for_ordinary_paths(mod: ModuleType) -> None:
    """An ordinary path yields no reminder.

    Args:
        mod: The script module under test.
    """
    assert mod.reminder("backend/main.go") is None


def run_main(mod: ModuleType, monkeypatch: pytest.MonkeyPatch, stdin: str) -> str:
    """Run `main` with mocked stdin and capture its stdout.

    Args:
        mod: The module.
        monkeypatch: The pytest monkeypatch.
        stdin: The text on stdin.

    Returns:
        What `main` printed.
    """
    monkeypatch.setattr("sys.stdin", io.StringIO(stdin))
    out = io.StringIO()
    monkeypatch.setattr("sys.stdout", out)
    mod.main()
    return out.getvalue()


def test_main_emits_hook_output_for_a_design_surface(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A design path produces the additional-context JSON.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    payload = json.dumps({"tool_input": {"file_path": "docs/decisions/0001-x.md"}})
    out = json.loads(run_main(mod, monkeypatch, payload))
    assert out["hookSpecificOutput"]["hookEventName"] == "PreToolUse"
    assert "docs/decisions/0001-x.md" in out["hookSpecificOutput"]["additionalContext"]


@pytest.mark.parametrize(
    "stdin",
    ["not json", json.dumps({"tool_input": {"file_path": "a.go"}}), json.dumps({"tool_input": None}), "{}"],
)
def test_main_is_silent_when_nothing_applies(mod: ModuleType, monkeypatch: pytest.MonkeyPatch, stdin: str) -> None:
    """A parse error, an ordinary path and a missing path print nothing.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        stdin: The text on stdin.
    """
    assert run_main(mod, monkeypatch, stdin) == ""


def test_entry_point_runs_main(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    """Running as `__main__` reads stdin and prints the reminder.

    Args:
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps({"tool_input": {"file_path": "boundary/openapi.yaml"}})))
    runpy.run_path(str(SCRIPT), run_name="__main__")
    assert "DESIGN/DECISION" in capsys.readouterr().out
