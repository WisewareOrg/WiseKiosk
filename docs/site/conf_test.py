"""Tests for the Sphinx configuration `conf.py`."""

from fnmatch import fnmatchcase
from pathlib import Path
from unittest.mock import MagicMock

from script_mock import load_script

DECISIONS = Path(__file__).resolve().parents[1] / "decisions"


class TestConf:
    """The toctree shim `conf.py` registers with Sphinx."""

    def test_the_decisions_readme_gains_a_toctree_naming_every_decision_page(self) -> None:
        """The appended toctree's globs match each ADR page and the template, and not the README itself."""
        conf = load_script("docs/site/conf.py")
        source = ["text"]
        conf._nest_adrs_under_readme(MagicMock(), "decisions/README", source)
        appended = source[0].removeprefix("text")
        assert appended.lstrip().startswith("```{toctree}")
        globs = [line for line in appended.splitlines() if line and not line.startswith(("`", ":"))]
        pages = {path.stem for path in DECISIONS.glob("*.md")} - {"README"}
        assert pages
        assert {page for page in pages if any(fnmatchcase(page, glob) for glob in globs)} == pages
        assert not any(fnmatchcase("README", glob) for glob in globs)

    def test_another_document_is_left_as_read(self) -> None:
        """A document other than `decisions/README` gains nothing."""
        conf = load_script("docs/site/conf.py")
        source = ["text"]
        conf._nest_adrs_under_readme(MagicMock(), "ARCHITECTURE", source)
        assert source == ["text"]

    def test_setup_connects_the_hook(self) -> None:
        """`setup` registers the source-read hook."""
        conf = load_script("docs/site/conf.py")
        app = MagicMock()
        conf.setup(app)
        app.connect.assert_called_once_with("source-read", conf._nest_adrs_under_readme)
