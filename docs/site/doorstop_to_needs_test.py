"""Tests for `doorstop_to_needs.py`, run over temporary requirement trees."""

from pathlib import Path

import pytest

from script_mock import load_script

PATH = "docs/site/doorstop_to_needs.py"


def item_file(directory: Path, name: str, text: str) -> None:
    """Write an item file.

    Args:
        directory: The document directory.
        name: The file name.
        text: The YAML content.
    """
    directory.mkdir(parents=True, exist_ok=True)
    (directory / name).write_text(text, encoding="utf-8")


class TestDoorstopToNeeds:
    """The Doorstop YAML to sphinx-needs transform."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
        """Load the script with its directories in a temporary tree.

        Args:
            tmp_path: The test's temporary directory.
            monkeypatch: The pytest monkeypatch.
            capsys: The captured output.
        """
        self.tree = tmp_path
        self.capsys = capsys
        self.script = load_script(PATH)
        self.requirements = tmp_path / "requirements"
        self.output = tmp_path / "out"
        monkeypatch.setattr(self.script, "REQUIREMENTS_DIR", self.requirements)
        monkeypatch.setattr(self.script, "OUTPUT_DIR", self.output)
        monkeypatch.setattr(self.script, "ITEMS_DIR", self.output / "items")

    def test_load_items_reads_both_suffixes_skips_metadata_and_sorts(self) -> None:
        """Both suffixes are read, the metadata file is skipped, and items sort by id."""
        item_file(self.tree, ".doorstop.yml", "settings: {}\n")
        item_file(self.tree, "SRS002.yml", "text: two\n")
        item_file(self.tree, "SRS001.yaml", "text: one\n")
        assert self.script.load_items(self.tree) == [{"id": "SRS001", "text": "one"}, {"id": "SRS002", "text": "two"}]

    @pytest.mark.parametrize(
        ("item", "expected"),
        [
            ({"links": [{"SYS001": "abc"}, {"SYS002": None}]}, ["SYS001", "SYS002"]),
            ({"links": None}, []),
            ({}, []),
        ],
        ids=["links", "none", "absent"],
    )
    def test_parent_links_keep_only_each_links_key(self, item: dict, expected: list[str]) -> None:
        """Only each link's key crosses; no links is empty.

        Args:
            item: The Doorstop item.
            expected: The parent ids.
        """
        assert self.script.parent_links(item) == expected

    @pytest.mark.parametrize(
        ("item", "expected"),
        [
            ({"references": [{"path": "a.py", "type": "file"}, {"path": "b.py", "type": "file"}]}, ["a.py", "b.py"]),
            ({}, []),
            ({"references": [{"path": "a", "type": "file", "keyword": "k"}]}, []),
            ({"references": [{"path": "a", "type": "other"}]}, []),
        ],
        ids=["plain", "absent", "keyword", "other-type"],
    )
    def test_simple_references_list_plain_file_references_only(self, item: dict, expected: list[str]) -> None:
        """Plain file references are listed; any other shape yields none.

        Args:
            item: The Doorstop item.
            expected: The paths listed.
        """
        assert self.script.simple_references(item) == expected

    @pytest.mark.parametrize(
        ("body", "fence"),
        [("plain", "```"), ("a ``` b", "````"), ("a ` b", "```"), ("`````` x", "```````")],
        ids=["none", "run-of-three", "run-of-one", "run-of-six"],
    )
    def test_fence_is_longer_than_any_backtick_run_in_the_body(self, body: str, fence: str) -> None:
        """The fence is longer than any backtick run in the body, three at least.

        Args:
            body: The directive body.
            fence: The fence expected.
        """
        assert self.script.fence_for(body) == fence

    def test_render_need_directive_full_and_minimal(self) -> None:
        """A full item renders links and references; a bare one omits them and reads inactive."""
        full = {
            "id": "SRS001",
            "header": " Title ",
            "text": " Body \n",
            "active": True,
            "links": [{"SYS001": "x"}, {"SYS002": "y"}],
            "references": [{"path": "scripts/a.py", "type": "file"}],
        }
        assert self.script.render_need_directive(full, "srs") == (
            "```{srs} Title\n:id: SRS001\n:status: active\n:links: SYS001, SYS002\n\n"
            "Body\n\nReferences:\n- `scripts/a.py`\n```"
        )
        assert self.script.render_need_directive({"id": "SYS001"}, "sys") == (
            "```{sys} \n:id: SYS001\n:status: inactive\n\n\n```"
        )

    def test_render_pages_wrap_the_directive_and_the_toctree(self) -> None:
        """The item page and the sheet page wrap the directive and the toctree."""
        assert self.script.render_item_page({"id": "SYS001", "text": "t"}, "sys").startswith("# SYS001\n\n```{sys} \n")
        assert self.script.render_sheet_page("System needs", "sys", "SYS") == (
            '# System needs\n\n```{needextract}\n:filter: type == "sys"\n```\n\n'
            "```{toctree}\n:hidden:\n:glob:\n\nitems/SYS*\n```\n"
        )

    def test_main_writes_item_and_sheet_pages(self) -> None:
        """Each document yields one page per item plus a sheet page."""
        item_file(self.requirements / "sys", "SYS001.yml", "text: need\nactive: true\n")
        item_file(self.requirements / "srs", "SRS001.yml", "text: req\n")
        (self.requirements / "tst").mkdir()
        assert self.script.main() == 0
        assert (self.output / "items" / "SYS001.md").read_text(encoding="utf-8").startswith("# SYS001")
        assert (self.output / "tst.md").is_file()
        out = self.capsys.readouterr().out
        assert "Wrote 1 item page(s) and generated/requirements/sys.md" in out
        assert "Wrote 0 item page(s) and generated/requirements/tst.md" in out

    def test_run_as_a_script_exits_zero_having_written_beside_itself(self) -> None:
        """Run as `__main__` as if sitting in a temporary tree, the pages land in that tree."""
        (self.tree / "docs" / "site").mkdir(parents=True, exist_ok=True)
        item_file(self.tree / "docs" / "requirements" / "sys", "SYS001.yml", "text: need\n")
        for document in ("srs", "tst"):
            (self.tree / "docs" / "requirements" / document).mkdir(parents=True)
        with pytest.raises(SystemExit) as raised:
            load_script(PATH, "__main__", self.tree / "docs" / "site" / "doorstop_to_needs.py")
        assert raised.value.code == 0
        assert (self.tree / "docs" / "site" / "generated" / "requirements" / "items" / "SYS001.md").is_file()
