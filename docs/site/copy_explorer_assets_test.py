"""Tests for `copy_explorer_assets.py`, run over temporary trees."""

import importlib.util
import runpy
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "copy_explorer_assets.py"


@pytest.fixture
def mod(tmp_path: Path) -> ModuleType:
    """The script imported by path, with every path rooted in a temporary tree holding a schema and Swagger UI.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("copy_explorer_assets", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    vars(module)["ROOT"] = tmp_path
    vars(module)["VENDOR"] = tmp_path / "vendor"
    vars(module)["SWAGGER_UI_DIST"] = tmp_path / "swagger-ui-dist"
    vars(module)["LIKEC4_EMBED"] = tmp_path / "likec4-views.js"
    module.SWAGGER_UI_DIST.mkdir()
    for name in module.SWAGGER_UI_FILES:
        (module.SWAGGER_UI_DIST / name).write_text(name, encoding="utf-8")
    (tmp_path / "boundary").mkdir()
    (tmp_path / "boundary" / "openapi.yaml").write_text("openapi: 3.1.0\n", encoding="utf-8")
    return module


def test_main_copies_everything_when_the_bundle_exists(mod: ModuleType, capsys: pytest.CaptureFixture[str]) -> None:
    """Swagger UI files, the schema and the LikeC4 bundle land in `vendor/`, replacing a stale copy.

    Args:
        mod: The script module under test.
        capsys: The captured output.
    """
    mod.VENDOR.mkdir()
    (mod.VENDOR / "stale.txt").write_text("old", encoding="utf-8")
    mod.LIKEC4_EMBED.write_text("views", encoding="utf-8")
    mod.main()
    assert not (mod.VENDOR / "stale.txt").exists()
    assert (mod.VENDOR / "swagger-ui" / "swagger-ui-bundle.js").read_text(encoding="utf-8") == "swagger-ui-bundle.js"
    assert (mod.VENDOR / "openapi.yaml").read_text(encoding="utf-8") == "openapi: 3.1.0\n"
    assert (mod.VENDOR / "likec4" / "likec4-views.js").read_text(encoding="utf-8") == "views"
    assert "and likec4-views.js into" in capsys.readouterr().out


def test_main_skips_an_absent_likec4_bundle(mod: ModuleType, capsys: pytest.CaptureFixture[str]) -> None:
    """An absent bundle is reported and skipped.

    Args:
        mod: The script module under test.
        capsys: The captured output.
    """
    mod.main()
    out = capsys.readouterr().out
    assert "not found — skipping" in out
    assert "and no likec4-views.js into" in out
    assert not (mod.VENDOR / "likec4").exists()


def test_main_exits_on_a_missing_swagger_file(mod: ModuleType) -> None:
    """A required Swagger UI file that is absent ends the run with its path in the message.

    Args:
        mod: The script module under test.
    """
    (mod.SWAGGER_UI_DIST / "swagger-ui.css").unlink()
    with pytest.raises(SystemExit) as raised:
        mod.main()
    assert "swagger-ui.css is missing" in str(raised.value)


def test_entry_point_runs_main(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` calls `main`; its copy functions are mocked.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    calls: list[tuple[str, ...]] = []
    monkeypatch.setattr("shutil.rmtree", lambda *a, **_k: calls.append(("rmtree", *map(str, a))))
    monkeypatch.setattr("pathlib.Path.mkdir", lambda *_a, **_k: None)
    monkeypatch.setattr("shutil.copyfile", lambda *a, **_k: calls.append(("copy", *map(str, a))))
    monkeypatch.setattr("pathlib.Path.is_file", lambda _self: True)
    monkeypatch.setattr("pathlib.Path.exists", lambda _self: False)
    runpy.run_path(str(SCRIPT), run_name="__main__")
    assert [call[0] for call in calls] == ["copy"] * 5
