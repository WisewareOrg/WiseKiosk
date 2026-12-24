"""Tests for `check-secret-unwrap.py`; the git listing is mocked and the Go files are temporary."""

import importlib.util
import runpy
import subprocess
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "check-secret-unwrap.py"
DECLARATION = "func (s Secret) Reveal() string { return s.v }\n"


@pytest.fixture
def mod(tmp_path: Path) -> ModuleType:
    """The script imported by path, rooted at a temporary tree.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("check_secret_unwrap", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    vars(module)["ROOT"] = tmp_path
    return module


def tracked(monkeypatch: pytest.MonkeyPatch, *names: str) -> None:
    """Mock `git ls-files` to list the given paths.

    Args:
        monkeypatch: The pytest monkeypatch.
        *names: The tracked paths.
    """
    listing = "".join(f"{name}\0" for name in names).encode()
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: subprocess.CompletedProcess([], 0, listing))


def write(root: Path, name: str, text: str) -> None:
    """Write a file under the root.

    Args:
        root: The tree root.
        name: The repository-relative path.
        text: The content.
    """
    path = root / name
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def test_population_keeps_non_test_go_files_sorted(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Only `.go` files that are not `_test.go` remain, sorted.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    tracked(monkeypatch, "backend/b.go", "backend/a.go", "backend/a_test.go", "backend/notes.md")
    assert mod.population() == ["backend/a.go", "backend/b.go"]


def test_main_fails_on_an_empty_population(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """No Go file means a zero count proves nothing.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    tracked(monkeypatch)
    assert mod.main() == 1
    assert "the population this check reads is empty" in capsys.readouterr().err


def test_main_fails_on_a_tracked_file_missing_from_disk(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A tracked path that is absent is named.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    tracked(monkeypatch, "backend/gone.go")
    assert mod.main() == 1
    err = capsys.readouterr().err
    assert "tracked but absent from the working tree" in err
    assert "  backend/gone.go" in err


def test_main_fails_without_a_declaration(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A tree that declares no Reveal method is not judged.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    write(tmp_path, "backend/a.go", "package a\n")
    tracked(monkeypatch, "backend/a.go")
    assert mod.main() == 1
    assert "no Reveal method is declared" in capsys.readouterr().err


def test_main_fails_when_no_reference_remains(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A declaration with no call site fails with the restore hint.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    write(tmp_path, "backend/a.go", DECLARATION)
    tracked(monkeypatch, "backend/a.go")
    assert mod.main() == 1
    err = capsys.readouterr().err
    assert "0 non-test reference(s)" in err
    assert "The one legitimate unwrap site is gone" in err


def test_main_fails_on_an_extra_reference(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """Two references fail, each reported with its line, including a split selector.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    write(tmp_path, "backend/a.go", DECLARATION + "x := token.Reveal()\ny := token.\n\tReveal()\n")
    tracked(monkeypatch, "backend/a.go")
    assert mod.main() == 1
    err = capsys.readouterr().err
    assert "2 non-test reference(s)" in err
    assert "backend/a.go:2: x := token.Reveal()" in err
    assert "Remove the added site" in err


def test_main_passes_on_exactly_one_reference(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """One call site and one declaration pass.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    write(tmp_path, "backend/a.go", DECLARATION)
    write(tmp_path, "backend/b.go", "x := token.Reveal()\n")
    tracked(monkeypatch, "backend/a.go", "backend/b.go")
    assert mod.main() == 0
    assert "backend/b.go:1 is the only reference" in capsys.readouterr().out


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    tracked(monkeypatch)
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 1
