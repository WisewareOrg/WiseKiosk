"""Tests for the Sphinx configuration `conf.py`."""

from unittest.mock import MagicMock

from script_mock import load_script


class TestConf:
    """The toctree shim `conf.py` registers with Sphinx."""

    def test_the_decisions_readme_alone_gains_the_hidden_glob_toctree(self) -> None:
        """Only `decisions/README` has a toctree appended."""
        conf = load_script("docs/site/conf.py")
        source = ["text"]
        conf._nest_adrs_under_readme(MagicMock(), "decisions/README", source)
        assert source[0].startswith("text\n\n```{toctree}")
        assert source[0].endswith("[0-9]*\nTEMPLATE\n```\n")
        other = ["text"]
        conf._nest_adrs_under_readme(MagicMock(), "ARCHITECTURE", other)
        assert other == ["text"]

    def test_setup_connects_the_hook(self) -> None:
        """`setup` registers the source-read hook."""
        conf = load_script("docs/site/conf.py")
        app = MagicMock()
        conf.setup(app)
        app.connect.assert_called_once_with("source-read", conf._nest_adrs_under_readme)
