"""Tests for `copy_explorer_assets.py`, run over temporary trees."""

from pathlib import Path

import pytest

from script_mock import load_script

PATH = "docs/site/copy_explorer_assets.py"


class TestCopyExplorerAssets:
    """The build-time copy of Swagger UI, the schema and the LikeC4 bundle into `vendor/`."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
        """Root a copy of the script's tree in a temporary directory holding a schema and Swagger UI.

        Args:
            tmp_path: The test's temporary directory.
            monkeypatch: The pytest monkeypatch.
            capsys: The captured output.
        """
        self.tree = tmp_path
        self.capsys = capsys
        self.script = load_script(PATH)
        self.swagger = tmp_path / "docs" / "site" / "node_modules" / "swagger-ui-dist"
        self.swagger.mkdir(parents=True)
        for name in self.script.SWAGGER_UI_FILES:
            (self.swagger / name).write_text(name, encoding="utf-8")
        (tmp_path / "boundary").mkdir()
        (tmp_path / "boundary" / "openapi.yaml").write_text("openapi: 3.1.0\n", encoding="utf-8")
        self.vendor = tmp_path / "docs" / "site" / "vendor"
        self.likec4 = tmp_path / "docs" / "architecture" / "embed" / "likec4-views.js"
        monkeypatch.setattr(self.script, "ROOT", tmp_path)
        monkeypatch.setattr(self.script, "VENDOR", self.vendor)
        monkeypatch.setattr(self.script, "SWAGGER_UI_DIST", self.swagger)
        monkeypatch.setattr(self.script, "LIKEC4_EMBED", self.likec4)

    def test_main_copies_everything_when_the_bundle_exists(self) -> None:
        """Swagger UI files, the schema and the LikeC4 bundle land in `vendor/`, replacing a stale copy."""
        self.vendor.mkdir()
        (self.vendor / "stale.txt").write_text("old", encoding="utf-8")
        self.likec4.parent.mkdir(parents=True)
        self.likec4.write_text("views", encoding="utf-8")
        self.script.main()
        assert not (self.vendor / "stale.txt").exists()
        assert (self.vendor / "swagger-ui" / "swagger-ui-bundle.js").read_text(encoding="utf-8") == (
            "swagger-ui-bundle.js"
        )
        assert (self.vendor / "openapi.yaml").read_text(encoding="utf-8") == "openapi: 3.1.0\n"
        assert (self.vendor / "likec4" / "likec4-views.js").read_text(encoding="utf-8") == "views"
        assert "and likec4-views.js into" in self.capsys.readouterr().out

    def test_main_skips_an_absent_likec4_bundle(self) -> None:
        """An absent bundle is reported and skipped."""
        self.script.main()
        out = self.capsys.readouterr().out
        assert "not found — skipping" in out
        assert "and no likec4-views.js into" in out
        assert not (self.vendor / "likec4").exists()

    def test_main_exits_on_a_missing_swagger_file(self) -> None:
        """A required Swagger UI file that is absent ends the run with its path in the message."""
        (self.swagger / "swagger-ui.css").unlink()
        with pytest.raises(SystemExit) as raised:
            self.script.main()
        assert "swagger-ui.css is missing" in str(raised.value)

    def test_run_as_a_script_copies_into_the_tree_it_sits_in(self) -> None:
        """Run as `__main__` as if sitting in a temporary tree, `main` copies into that tree's `vendor/`."""
        load_script(PATH, "__main__", self.tree / "docs" / "site" / "copy_explorer_assets.py")
        assert (self.vendor / "swagger-ui" / "swagger-ui.css").is_file()
        assert (self.vendor / "openapi.yaml").is_file()
