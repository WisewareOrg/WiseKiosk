"""Tests for `check-fuzz.py`; every `go` call is mocked."""

import importlib.util
import json
import runpy
import subprocess
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "check-fuzz.py"


@pytest.fixture
def mod() -> ModuleType:
    """The script imported by path.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("check_fuzz", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def listed(*events: dict[str, str], returncode: int = 0) -> subprocess.CompletedProcess[str]:
    """Build a `go test -json -list` result.

    Args:
        *events: The JSON events, one per output line.
        returncode: The exit status.

    Returns:
        The completed process.
    """
    return subprocess.CompletedProcess([], returncode, "\n".join(json.dumps(event) for event in events), "err")


def output(package: str, text: str) -> dict[str, str]:
    """Build one `output` event.

    Args:
        package: The Go package.
        text: The output line.

    Returns:
        The event.
    """
    return {"Action": "output", "Package": package, "Output": text + "\n"}


def test_roster_keeps_only_fuzz_output_lines(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Fuzz names in output events are collected; everything else is dropped.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    result = listed(
        output("p/a", "FuzzOne"),
        {"Action": "run", "Package": "p/a", "Output": "FuzzSkipped\n"},
        output("p/a", "ok  p/a 0.1s"),
        {"Action": "start", "Package": "p/b"},
        output("p/b", "FuzzTwo"),
    )
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: result)
    assert mod.roster() == [("p/a", "FuzzOne"), ("p/b", "FuzzTwo")]


def test_roster_exits_when_listing_fails(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A failing list command ends the run with status 1 and the command's output.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: listed(returncode=2))
    with pytest.raises(SystemExit) as raised:
        mod.roster()
    assert raised.value.code == 1
    assert "go test -list exited 2; the roster is unmeasured" in capsys.readouterr().err


def test_main_with_no_targets_fails(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A roster of zero targets ran nothing.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    monkeypatch.setattr(mod, "roster", list)
    assert mod.main() == 1
    assert "no fuzz target found" in capsys.readouterr().err


def test_main_runs_each_target_and_counts(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """Every target runs with the budget; the summary counts targets and packages.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    commands: list[list[str]] = []
    monkeypatch.setattr(mod, "roster", lambda: [("p/a", "FuzzOne"), ("p/a", "FuzzTwo"), ("p/b", "FuzzThree")])

    def fake_run(command: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
        """Fake run.

        Args:
            command: The command line.
            **_kwargs: The mocked value.

        Returns:
            The mocked result.
        """
        commands.append(command)
        return subprocess.CompletedProcess(command, 0)

    monkeypatch.setattr(subprocess, "run", fake_run)
    assert mod.main() == 0
    assert [command[4] for command in commands] == ["p/a", "p/a", "p/b"]
    assert "-fuzz" in commands[0]
    assert "^FuzzOne$" in commands[0]
    assert capsys.readouterr().out == "3 fuzz target(s) over 2 package(s), 10s each\n"


def test_main_stops_at_the_first_failure(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """The first failing target ends the run with that run's status.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    monkeypatch.setattr(mod, "roster", lambda: [("p/a", "FuzzOne"), ("p/b", "FuzzTwo")])
    calls: list[list[str]] = []

    def fake_run(command: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
        """Fake run.

        Args:
            command: The command line.
            **_kwargs: The mocked value.

        Returns:
            The mocked result.
        """
        calls.append(command)
        return subprocess.CompletedProcess(command, 7)

    monkeypatch.setattr(subprocess, "run", fake_run)
    assert mod.main() == 7
    assert len(calls) == 1
    assert "p/a FuzzOne failed" in capsys.readouterr().err


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: listed())
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 1
