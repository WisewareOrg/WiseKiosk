"""Tests for `check-dead-test.py`; every runner and git call is mocked."""

import importlib.util
import json
import runpy
import subprocess
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "check-dead-test.py"


@pytest.fixture
def mod(tmp_path: Path) -> ModuleType:
    """The script imported by path, with `ROOT` set to a temporary tree.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("check_dead_test", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    vars(module)["ROOT"] = tmp_path
    return module


def completed(stdout: bytes = b"", returncode: int = 0, stderr: bytes = b"") -> subprocess.CompletedProcess[bytes]:
    """Build a finished-process mock.

    Args:
        stdout: The captured stdout.
        returncode: The exit status.
        stderr: The captured stderr.

    Returns:
        The completed process.
    """
    return subprocess.CompletedProcess([], returncode, stdout, stderr)


def test_fail_reports_each_problem(mod: ModuleType, capsys: pytest.CaptureFixture[str]) -> None:
    """The count and every problem go to stderr; the status is 1.

    Args:
        mod: The script module under test.
        capsys: The captured output.
    """
    assert mod.fail(["a", "b"]) == 1
    assert capsys.readouterr().err == "2 problem(s):\n  a\n  b\n"


def test_run_returns_stdout(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A successful command yields its stdout and passes the environment on.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    seen = {}

    def fake_run(command: list[str], **kwargs: object) -> subprocess.CompletedProcess[bytes]:
        """Fake run.

        Args:
            command: The command line.
            **kwargs: The mocked value.

        Returns:
            The mocked result.
        """
        seen.update(kwargs, command=command)
        return completed(b"out")

    monkeypatch.setattr(subprocess, "run", fake_run)
    failures: list[str] = []
    assert mod.run(["tool", "x"], failures, {"A": "1"}) == "out"
    assert failures == []
    assert seen["env"] == {"A": "1"}
    assert seen["cwd"] == mod.ROOT


def test_run_records_an_unrunnable_command(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """An OSError is recorded and yields None.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """

    def fake_run(*_args: object, **_kwargs: object) -> subprocess.CompletedProcess[bytes]:
        """Fake run.

        Args:
            *_args: The mocked value.
            **_kwargs: The mocked value.

        Returns:
            The mocked result.
        """
        raise OSError("missing")

    monkeypatch.setattr(subprocess, "run", fake_run)
    failures: list[str] = []
    assert mod.run(["tool"], failures) is None
    assert failures == ["tool could not be run (missing) — this measured no reach"]


def test_run_records_a_failing_command(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A non-zero exit is recorded with the last stderr line.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: completed(returncode=3, stderr=b"first\nlast\n"))
    failures: list[str] = []
    assert mod.run(["tool", "x"], failures) is None
    assert failures == ["`tool x` exited 3 (last) — this measured no reach"]


def test_tracked_and_untracked_split_git_output(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Both listings split on NUL and drop empties.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(subprocess, "run", lambda *_a, **_k: completed(b"a_test.go\0b.spec.ts\0"))
    assert mod.tracked() == {"a_test.go", "b.spec.ts"}
    assert mod.untracked() == ["a_test.go", "b.spec.ts"]


def test_relative_inside_and_outside(mod: ModuleType, tmp_path: Path) -> None:
    """A path under the root is spelled relative; one outside is None.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    assert mod.relative(tmp_path / "a" / "b.go") == "a/b.go"
    assert mod.relative("/") is None


def test_go_reach_parses_concatenated_json(mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Concatenated package objects yield their test files that land inside the tree.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
    """
    one = {"Dir": str(tmp_path / "p"), "TestGoFiles": ["a_test.go"], "XTestGoFiles": ["x_test.go"]}
    two = {"Dir": "/elsewhere", "TestGoFiles": ["o_test.go"]}
    three = {"Dir": str(tmp_path / "q")}
    listing = "\n" + "\n".join(json.dumps(item) for item in (one, two, three)) + "\n"
    monkeypatch.setattr(mod, "run", lambda *_a, **_k: listing)
    assert mod.go_reach([]) == {"p/a_test.go", "p/x_test.go"}


def test_go_reach_unmeasured(mod: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A failed `go list` leaves an empty reach.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(mod, "run", lambda *_a, **_k: None)
    assert mod.go_reach([]) == set()


def _runner(monkeypatch: pytest.MonkeyPatch, mod: ModuleType, stdout: str | None, write: str | None) -> None:
    """Mock the runner call, optionally writing the listing file it is asked for.

    Args:
        monkeypatch: The pytest monkeypatch.
        mod: The module.
        stdout: What `run` returns.
        write: The text to write to the listing path, or None to write nothing.
    """

    def fake_run(command: list[str], _failures: list[str], env: dict[str, str] | None = None) -> str | None:
        """Fake run.

        Args:
            command: The command line.
            _failures: Collects reasons.
            env: The environment.

        Returns:
            The mocked result.
        """
        target = command[-1] if "--json" in command else (env or {})["PLAYWRIGHT_JSON_OUTPUT_NAME"]
        if write is not None:
            Path(target).write_text(write, encoding="utf-8")
        return stdout

    monkeypatch.setattr(mod, "run", fake_run)


def test_vitest_reach_cases(mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """The listing is read; a failed run or a missing listing leaves an empty reach.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
    """
    entries = [{"file": str(tmp_path / "f" / "a.test.ts")}, {"file": "/elsewhere/b.test.ts"}]
    _runner(monkeypatch, mod, "", json.dumps(entries))
    failures: list[str] = []
    assert mod.vitest_reach("f", failures) == {"f/a.test.ts"}
    _runner(monkeypatch, mod, None, None)
    assert mod.vitest_reach("f", failures) == set()
    _runner(monkeypatch, mod, "", None)
    assert mod.vitest_reach("f", failures) == set()
    assert failures == ["vitest list over f wrote no listing — this measured no reach"]


def test_vitest_reach_asks_the_roots_own_binary(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """The directory's own installed Vitest is run with that directory as its root.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
    """
    seen: list[list[str]] = []

    def fake_run(command: list[str], _failures: list[str]) -> str:
        """Fake run.

        Args:
            command: The command line.
            _failures: Collects reasons.

        Returns:
            The mocked result.
        """
        seen.append(command)
        Path(command[-1]).write_text(json.dumps([{"file": str(tmp_path / "docs/site/x.test.ts")}]), encoding="utf-8")
        return ""

    monkeypatch.setattr(mod, "run", fake_run)
    assert mod.vitest_reach("docs/site", []) == {"docs/site/x.test.ts"}
    assert seen[0][0] == str(tmp_path / "docs/site/node_modules/.bin/vitest")
    assert seen[0][seen[0].index("--root") + 1] == "docs/site"


def test_playwright_reach_cases(mod: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Nested suites are walked; a failed run or a missing report leaves an empty reach.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        tmp_path: The test's temporary directory.
    """
    report = {
        "config": {"rootDir": str(tmp_path / "frontend")},
        "suites": [
            {"file": "e2e/a.spec.ts", "suites": [{"suites": [{"file": "e2e/b.spec.ts"}]}]},
            {"file": "../../outside.spec.ts"},
        ],
    }
    _runner(monkeypatch, mod, "", json.dumps(report))
    failures: list[str] = []
    assert mod.playwright_reach("frontend/playwright.config.ts", failures) == {
        "frontend/e2e/a.spec.ts",
        "frontend/e2e/b.spec.ts",
    }
    _runner(monkeypatch, mod, None, None)
    assert mod.playwright_reach("c", failures) == set()
    _runner(monkeypatch, mod, "", None)
    assert mod.playwright_reach("c", failures) == set()
    assert failures == ["playwright --list over c wrote no report — this measured no reach"]
    _runner(monkeypatch, mod, "", json.dumps({"config": {"rootDir": "/"}}))
    assert mod.playwright_reach("c", failures) == set()


def _wire(
    mod: ModuleType,
    monkeypatch: pytest.MonkeyPatch,
    *,
    population: set[str],
    untracked: list[str],
    go: set[str],
    failures: list[str] | None = None,
) -> None:
    """Mock every probe `main` composes.

    Args:
        mod: The module.
        monkeypatch: The pytest monkeypatch.
        population: The tracked test files.
        untracked: The untracked paths.
        go: The Go reach.
        failures: Reasons to append to the failure list, if any.
    """
    monkeypatch.setattr(mod, "tracked", lambda: population)
    monkeypatch.setattr(mod, "untracked", lambda: untracked)

    def go_reach(sink: list[str]) -> set[str]:
        """Go reach.

        Args:
            sink: Collects reasons.

        Returns:
            The mocked result.
        """
        sink.extend(failures or [])
        return go

    monkeypatch.setattr(mod, "go_reach", go_reach)
    monkeypatch.setattr(mod, "vitest_reach", lambda root, _sink: {f"{root}/v.test.ts"})
    monkeypatch.setattr(mod, "playwright_reach", lambda _config, _sink: {"p.spec.ts"})


def test_main_requires_a_population(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """An empty population fails.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    _wire(mod, monkeypatch, population=set(), untracked=[], go=set())
    assert mod.main() == 1
    assert "no tracked test file was resolved" in capsys.readouterr().err


def test_main_requires_a_playwright_config(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """No Playwright config fails, with untracked test files named first.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    _wire(mod, monkeypatch, population={"a_test.go"}, untracked=["x.spec.ts", "notes.txt"], go=set())
    assert mod.main() == 1
    err = capsys.readouterr().err
    assert "x.spec.ts: untracked" in err
    assert "notes.txt" not in err
    assert "no Playwright config found" in err


def test_main_fails_closed_on_unmeasured_reach(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A failed probe reports the failure and not a difference.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    (mod.ROOT / "frontend").mkdir()
    (mod.ROOT / "frontend" / "playwright.config.ts").write_text("", encoding="utf-8")
    _wire(mod, monkeypatch, population={"a_test.go"}, untracked=[], go=set(), failures=["go list failed"])
    assert mod.main() == 1
    err = capsys.readouterr().err
    assert "go list failed" in err
    assert "reached by no configured runner" not in err


def test_main_reports_dead_and_clean(
    mod: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A test file no runner reaches fails; a fully reached population passes.

    Args:
        mod: The script module under test.
        monkeypatch: The pytest monkeypatch.
        capsys: The captured output.
    """
    (mod.ROOT / "frontend").mkdir()
    (mod.ROOT / "frontend" / "playwright.config.ts").write_text("", encoding="utf-8")
    _wire(mod, monkeypatch, population={"a_test.go", "dead_test.go"}, untracked=[], go={"a_test.go"})
    assert mod.main() == 1
    assert "dead_test.go: committed, named as a test, and reached by no configured runner" in capsys.readouterr().err
    _wire(mod, monkeypatch, population={"a_test.go"}, untracked=[], go={"a_test.go"})
    assert mod.main() == 0
    assert capsys.readouterr().out == "1 test file(s), all reached: 1 go, 2 vitest, 1 playwright.\n"


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status; a failing `git` call is the mocked cause.

    Args:
        monkeypatch: The pytest monkeypatch.
    """

    def fake_run(*_args: object, **_kwargs: object) -> subprocess.CompletedProcess[bytes]:
        """Fake run.

        Args:
            *_args: The mocked value.
            **_kwargs: The mocked value.

        Returns:
            The mocked result.
        """
        return completed(b"")

    monkeypatch.setattr(subprocess, "run", fake_run)
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 1
