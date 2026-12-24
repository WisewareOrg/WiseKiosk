"""Tests for `doorstop_to_needs.py`, run over temporary requirement trees."""

import importlib.util
import runpy
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "doorstop_to_needs.py"


@pytest.fixture
def mod(tmp_path: Path) -> ModuleType:
    """The script imported by path, with its directories in a temporary tree.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("doorstop_to_needs", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    vars(module)["REQUIREMENTS_DIR"] = tmp_path / "requirements"
    vars(module)["OUTPUT_DIR"] = tmp_path / "out"
    vars(module)["ITEMS_DIR"] = module.OUTPUT_DIR / "items"
    return module


def item_file(directory: Path, name: str, text: str) -> None:
    """Write an item file.

    Args:
        directory: The document directory.
        name: The file name.
        text: The YAML content.
    """
    directory.mkdir(parents=True, exist_ok=True)
    (directory / name).write_text(text, encoding="utf-8")


def test_load_items_sorts_and_skips_metadata(mod: ModuleType, tmp_path: Path) -> None:
    """Both suffixes are read, the metadata file is skipped, and items sort by id.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    item_file(tmp_path, ".doorstop.yml", "settings: {}\n")
    item_file(tmp_path, "SRS002.yml", "text: two\n")
    item_file(tmp_path, "SRS001.yaml", "text: one\n")
    assert mod.load_items(tmp_path) == [{"id": "SRS001", "text": "one"}, {"id": "SRS002", "text": "two"}]


def test_parent_links(mod: ModuleType) -> None:
    """Only each link's key crosses; no links is empty.

    Args:
        mod: The script module under test.
    """
    assert mod.parent_links({"links": [{"SYS001": "abc"}, {"SYS002": None}]}) == ["SYS001", "SYS002"]
    assert mod.parent_links({"links": None}) == []
    assert mod.parent_links({}) == []


def test_simple_references(mod: ModuleType) -> None:
    """Plain file references are listed; any other shape yields none.

    Args:
        mod: The script module under test.
    """
    plain = {"references": [{"path": "a.py", "type": "file"}, {"path": "b.py", "type": "file"}]}
    assert mod.simple_references(plain) == ["a.py", "b.py"]
    assert mod.simple_references({}) == []
    assert mod.simple_references({"references": [{"path": "a", "type": "file", "keyword": "k"}]}) == []
    assert mod.simple_references({"references": [{"path": "a", "type": "other"}]}) == []


def test_fence_for(mod: ModuleType) -> None:
    """The fence is longer than any backtick run in the body, three at least.

    Args:
        mod: The script module under test.
    """
    assert mod.fence_for("plain") == "```"
    assert mod.fence_for("a ``` b") == "````"
    assert mod.fence_for("a ` b") == "```"
    assert mod.fence_for("`````` x") == "```````"


def test_render_need_directive_full_and_minimal(mod: ModuleType) -> None:
    """A full item renders links and references; a bare one omits them and reads inactive.

    Args:
        mod: The script module under test.
    """
    full = {
        "id": "SRS001",
        "header": " Title ",
        "text": " Body \n",
        "active": True,
        "links": [{"SYS001": "x"}, {"SYS002": "y"}],
        "references": [{"path": "scripts/a.py", "type": "file"}],
    }
    assert mod.render_need_directive(full, "srs") == (
        "```{srs} Title\n:id: SRS001\n:status: active\n:links: SYS001, SYS002\n\nBody\n\nReferences:\n- `scripts/a.py`\n```"
    )
    assert mod.render_need_directive({"id": "SYS001"}, "sys") == "```{sys} \n:id: SYS001\n:status: inactive\n\n\n```"


def test_render_pages(mod: ModuleType) -> None:
    """The item page and the sheet page wrap the directive and the toctree.

    Args:
        mod: The script module under test.
    """
    assert mod.render_item_page({"id": "SYS001", "text": "t"}, "sys").startswith("# SYS001\n\n```{sys} \n")
    assert mod.render_sheet_page("System needs", "sys", "SYS") == (
        '# System needs\n\n```{needextract}\n:filter: type == "sys"\n```\n\n'
        "```{toctree}\n:hidden:\n:glob:\n\nitems/SYS*\n```\n"
    )


def test_main_writes_item_and_sheet_pages(mod: ModuleType, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Each document yields one page per item plus a sheet page.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    item_file(mod.REQUIREMENTS_DIR / "sys", "SYS001.yml", "text: need\nactive: true\n")
    item_file(mod.REQUIREMENTS_DIR / "srs", "SRS001.yml", "text: req\n")
    (mod.REQUIREMENTS_DIR / "tst").mkdir()
    assert mod.main() == 0
    assert (mod.ITEMS_DIR / "SYS001.md").read_text(encoding="utf-8").startswith("# SYS001")
    assert (mod.OUTPUT_DIR / "tst.md").is_file()
    out = capsys.readouterr().out
    assert "Wrote 1 item page(s) and generated/requirements/sys.md" in out
    assert "Wrote 0 item page(s) and generated/requirements/tst.md" in out


def test_entry_point_exits_zero(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status; the file system is mocked.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr("pathlib.Path.mkdir", lambda *_a, **_k: None)
    monkeypatch.setattr("pathlib.Path.glob", lambda *_a, **_k: [])
    monkeypatch.setattr("pathlib.Path.write_text", lambda *_a, **_k: 0)
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 0
