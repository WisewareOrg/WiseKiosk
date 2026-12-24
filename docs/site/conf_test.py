"""Tests for the Sphinx configuration `conf.py`."""

import importlib.util
from pathlib import Path
from types import ModuleType
from unittest.mock import MagicMock

import pytest

SCRIPT = Path(__file__).resolve().parent / "conf.py"


@pytest.fixture
def conf() -> ModuleType:
    """The configuration imported by path.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("site_conf", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_settings_name_the_site(conf: ModuleType) -> None:
    """The project, theme and root document are set.

    Args:
        conf: The configuration module.
    """
    assert conf.project == "WiseKiosk"
    assert conf.html_theme == "furo"
    assert conf.root_doc == "site/index"


def test_nest_adrs_appends_a_toctree_to_the_decisions_readme(conf: ModuleType) -> None:
    """Only `decisions/README` gains the hidden glob toctree.

    Args:
        conf: The configuration module.
    """
    source = ["text"]
    conf._nest_adrs_under_readme(MagicMock(), "decisions/README", source)
    assert source[0].startswith("text\n\n```{toctree}")
    assert source[0].endswith("[0-9]*\nTEMPLATE\n```\n")
    other = ["text"]
    conf._nest_adrs_under_readme(MagicMock(), "ARCHITECTURE", other)
    assert other == ["text"]


def test_setup_connects_the_hook(conf: ModuleType) -> None:
    """`setup` registers the source-read hook.

    Args:
        conf: The configuration module.
    """
    app = MagicMock()
    conf.setup(app)
    app.connect.assert_called_once_with("source-read", conf._nest_adrs_under_readme)
