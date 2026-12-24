"""Tests for `check-restart-policy.py`, run against temporary recipes."""

import importlib.util
import runpy
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "check-restart-policy.py"

GOOD = """# the recipe
name: kiosk

services:
  app:
    # the policy
    restart: "unless-stopped"   # kept
    ports:
      - "80:80"
  db:
    restart: unless-stopped
"""


def execute(root: Path, recipe: str | None) -> tuple[int, ModuleType]:
    """Run the script's `main` against a recipe in a temporary root.

    Args:
        root: The temporary tree root.
        recipe: The recipe text, or None for no recipe file.

    Returns:
        The exit status and the imported module.
    """
    spec = importlib.util.spec_from_file_location("check_restart_policy", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    vars(module)["ROOT"] = root
    if recipe is not None:
        (root / "deploy").mkdir()
        (root / "deploy" / "compose.yaml").write_text(recipe, encoding="utf-8")
    return module.main(), module


def test_a_conforming_recipe_passes(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Every service declaring `unless-stopped` passes, quotes and comments aside.

    Args:
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    status, _ = execute(tmp_path, GOOD)
    assert status == 0
    assert capsys.readouterr().out == "2 service(s) in deploy/compose.yaml declare restart 'unless-stopped'.\n"


def test_an_absent_recipe_fails(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """No recipe means nothing was read.

    Args:
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    status, _ = execute(tmp_path, None)
    assert status == 1
    assert "deploy/compose.yaml is absent, so this read no recipe" in capsys.readouterr().err


def test_a_recipe_without_services_fails(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A layout with no top-level services key examines nothing.

    Args:
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    status, _ = execute(tmp_path, "name: kiosk\n")
    assert status == 1
    assert "declares no top-level 'services' key" in capsys.readouterr().err


def test_an_empty_services_key_fails(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A services key with nothing under it fails.

    Args:
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    status, _ = execute(tmp_path, "services:\nname: kiosk\n")
    assert status == 1
    assert "declares 'services' with nothing under it" in capsys.readouterr().err


def test_each_deviation_is_reported(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A missing policy, a wrong value, a service with no keys, a nested key and a stray key each fail.

    Args:
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    recipe = (
        "services:\n"
        "  app:\n"
        "    image: x\n"
        "  db:\n"
        "    restart: always\n"
        "  empty:\n"
        "  deep:\n"
        "    build:\n"
        "      restart: unless-stopped\n"
        "# restart: commented\n"
        "other:\n"
        "  restart: unless-stopped\n"
    )
    status, _ = execute(tmp_path, recipe)
    assert status == 1
    err = capsys.readouterr().err
    assert "service 'app' declares no restart policy" in err
    assert "service 'db' declares restart 'always', expected 'unless-stopped'" in err
    assert "service 'empty' declares no restart policy" in err
    assert "service 'deep' declares no restart policy" in err
    assert "deploy/compose.yaml:9: a 'restart' key sits outside every service's own keys" in err
    assert "deploy/compose.yaml:12: a 'restart' key sits outside" in err
    assert "commented" not in err
    assert "(6)" in err


def test_scalar_strips_comments_and_quotes(tmp_path: Path) -> None:
    """A scalar is read without its trailing comment or its matching quotes.

    Args:
        tmp_path: The test's temporary directory.
    """
    _, module = execute(tmp_path, GOOD)
    scalar = module.scalar
    assert scalar(None) == ""
    assert scalar(" 'a b' # note") == "a b"
    assert scalar(' "x"') == "x"
    assert scalar(" 'x\"") == "'x\""
    assert scalar(" '") == "'"


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status; a recipe mocked as absent gives 1.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(Path, "is_file", lambda _self: False)
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 1
