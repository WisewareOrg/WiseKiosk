"""Tests for `adr-rev-reach.py`, run over throwaway git repositories."""

import subprocess
from pathlib import Path

import pytest

from script_mock import load_script

PATH = "scripts/adr-rev-reach.py"


def cite(number: int, rev: int | None = None) -> str:
    """Build a citation shape at run time, so no source line of this file is a citation.

    Args:
        number: The cited ADR's number.
        rev: The pinned rev, or None for a citation without one.

    Returns:
        The citation text.
    """
    text = f"{'AD'}R {number:04d}"
    return text if rev is None else f"{text} rev {rev}"


def adr(rev: int, body: str, revisions: str | None = None) -> str:
    """Build an ADR file's text.

    Args:
        rev: The head rev.
        body: The text of the decision section.
        revisions: The *Revisions* section's lines, or a default changelog.

    Returns:
        The ADR text.
    """
    log = revisions if revisions is not None else f"- **rev {rev}** — rev {rev} note.\n  continued here.\n"
    return f"# ADR\n\n**Rev:** {rev}\n\n## Decision\n\n{body}\n\n## Revisions\n\n{log}"


def git(repo: Path, *arguments: str) -> None:
    """Run git in a throwaway repository.

    Args:
        repo: The repository directory.
        *arguments: The git subcommand and its arguments.
    """
    subprocess.run(
        ["git", "-c", "user.name=t", "-c", "user.email=t@example.invalid", *arguments],
        cwd=repo,
        check=True,
        capture_output=True,
    )


def put(repo: Path, files: dict[str, str | bytes | None]) -> None:
    """Write files into a repository, deleting those mapped to None.

    Args:
        repo: The repository directory.
        files: Repository-relative path mapped to its content.
    """
    for name, content in files.items():
        path = repo / name
        if content is None:
            path.unlink()
            continue
        path.parent.mkdir(parents=True, exist_ok=True)
        if isinstance(content, bytes):
            path.write_bytes(content)
        else:
            path.write_text(content, encoding="utf-8")


ADR_PATH = "docs/decisions/0001-one.md"
OTHER_PATH = "docs/decisions/0002-two.md"
CITER = "docs/guide.md"


class TestAdrRevReach:
    """The sweep that lists citations re-pinned without their sentence being edited."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
        """Point the script at an empty repository on branch `main`.

        Args:
            tmp_path: The test's temporary directory.
            capsys: The captured output.
        """
        git(tmp_path, "init", "-q", "-b", "main")
        self.repo = tmp_path
        self.capsys = capsys
        self.script = load_script(PATH)
        vars(self.script)["ROOT"] = tmp_path

    def commit(self, files: dict[str, str | bytes | None], message: str = "c") -> str:
        """Commit files to the repository.

        Args:
            files: The files to write or delete.
            message: The commit message.

        Returns:
            The new commit's id.
        """
        put(self.repo, files)
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-q", "--allow-empty", "-m", message)
        return subprocess.run(
            ["git", "rev-parse", "HEAD"], cwd=self.repo, check=True, capture_output=True, text=True
        ).stdout.strip()

    def test_fail_prints_and_returns_two(self) -> None:
        """A setup error is reported on stderr with status 2."""
        assert self.script.fail("boom") == 2
        assert "adr-rev-reach: boom" in self.capsys.readouterr().err

    def test_default_base_is_the_merge_base_or_none(self) -> None:
        """The merge base with main is found once a commit exists, and is None before."""
        assert self.script.default_base() is None
        sha = self.commit({"a.txt": "a"})
        assert self.script.default_base() == sha

    def test_resolved_distinguishes_refs(self) -> None:
        """None and a real commit resolve; an unknown ref does not."""
        sha = self.commit({"a.txt": "a"})
        assert self.script.resolved(None)
        assert self.script.resolved(sha)
        assert not self.script.resolved("nope")

    def test_listing_reads_the_worktree_and_a_ref(self) -> None:
        """The worktree listing is the index; a ref's listing is its tree."""
        sha = self.commit({"a.txt": "a"})
        put(self.repo, {"b.txt": "b"})
        git(self.repo, "add", "b.txt")
        assert self.script.listing(None) == ["a.txt", "b.txt"]
        assert self.script.listing(sha) == ["a.txt"]

    def test_read_reports_each_reason(self) -> None:
        """Text decodes; binary and a missing path each name their own reason."""
        sha = self.commit({"t.txt": "text", "b.bin": b"\xff\xfe"})
        assert self.script.read(None, "t.txt") == ("text", None)
        assert self.script.read(sha, "t.txt") == ("text", None)
        assert self.script.read(None, "b.bin") == (None, "not decodable as text")
        assert self.script.read(sha, "missing") == (None, "tracked, but no content at this tree")

    def test_masked_blanks_every_rev_pin(self) -> None:
        """Every rev pin is replaced by a placeholder."""
        assert self.script.masked(f"{cite(1, 3)} and rev 12") == f"{cite(1)} rev ~ and rev ~"

    def test_revisions_lines_cover_entries_and_continuations(self) -> None:
        """Changelog entries and their continuations are exempt, other lines are not."""
        text = (
            "## Decision\n- **rev 1** — x\n## Revisions\n\n- **rev 2** — a\n  more\nplain\n  stray\n- **rev 1** — b\n"
        )
        assert self.script.revisions_lines(text) == {4, 5, 8}

    def test_substance_drops_the_head_and_revisions_and_masks_pins(self) -> None:
        """The head rev line and the Revisions section are removed and pins are masked."""
        text = adr(2, f"uses {cite(2, 4)}.")
        assert self.script.substance(text) == f"# ADR\n\n\n## Decision\n\nuses {cite(2)} rev ~.\n"

    @pytest.mark.parametrize(
        ("text", "expected"),
        [
            (
                adr(2, "b", "- **rev 1** — old.\n- **rev 2** — new\n  more\n\n- **rev 0** — ancient\n"),
                "- **rev 2** — new more",
            ),
            ("**Rev:** 1\n**Rev:** 2\n", None),
            (adr(3, "b", "- **rev 1** — old.\n"), None),
            ("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\nnot indented\n", "- **rev 1** — a"),
            ("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\n- **rev 0** — b\n", "- **rev 1** — a"),
            ("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\n## Next\n", "- **rev 1** — a"),
            ("**Rev:** 1\n\nfree text\n## Revisions\n- **rev 2** — a\n", None),
        ],
        ids=[
            "joined",
            "two-heads",
            "head-without-entry",
            "unindented-stop",
            "older-entry-stop",
            "section-stop",
            "wrong-rev",
        ],
    )
    def test_latest_revision_line(self, text: str, expected: str | None) -> None:
        """The head rev's changelog line is found, joined and bounded.

        Args:
            text: The ADR text.
            expected: The line found, or None.
        """
        assert self.script.latest_revision_line(text) == expected

    def test_adrs_collects_valid_files_and_reports_the_rest(self) -> None:
        """Valid ADRs are read; unreadable, headless and non-ADR files are handled."""
        sha = self.commit(
            {
                ADR_PATH: adr(1, "b"),
                "docs/decisions/0003-bad.md": b"\xff\xfe",
                "docs/decisions/0004-two.md": "**Rev:** 1\n**Rev:** 2\n",
                "docs/decisions/README.md": "ignored",
                "docs/decisions/sub/0005-x.md": "ignored",
                "x.md": "ignored",
            }
        )
        problems: list[str] = []
        found = self.script.adrs(sha, problems)
        assert list(found) == ["0001"]
        assert found["0001"][0] == 1
        assert len(problems) == 2
        assert any("not decodable" in problem for problem in problems)
        assert any("declares 2" in problem and sha in problem for problem in problems)
        worktree: list[str] = []
        self.script.adrs(None, worktree)
        assert any("the worktree" in problem for problem in worktree)

    def test_revved_splits_on_body_change_and_flags_empty_trees(self) -> None:
        """Moved ADRs split on body change; unchanged and new ones are skipped; an empty ref is a problem."""
        base = self.commit(
            {
                ADR_PATH: adr(1, "old claim"),
                OTHER_PATH: adr(1, "same claim"),
                "docs/decisions/0004-four.md": adr(1, "static"),
            }
        )
        head = self.commit(
            {
                ADR_PATH: adr(2, "new claim"),
                OTHER_PATH: adr(2, "same claim"),
                "docs/decisions/0003-three.md": adr(1, "added"),
            }
        )
        problems: list[str] = []
        substantive, administrative = self.script.revved(base, head, problems)
        assert problems == []
        assert list(substantive) == ["0001"]
        assert substantive["0001"] == (1, 2, ADR_PATH, "- **rev 2** — rev 2 note. continued here.")
        assert list(administrative) == ["0002"]
        gone = dict.fromkeys([ADR_PATH, OTHER_PATH, "docs/decisions/0003-three.md", "docs/decisions/0004-four.md"])
        self.script.revved(self.commit(gone), None, problems)
        assert len(problems) == 2

    def test_pin_only_with_nothing_moved_does_no_work(self) -> None:
        """No moved ADR means no work and no tree walk."""
        assert self.script.pin_only("a", "b", {}, []) == ({}, [])

    def test_pin_only_finds_swept_lines_and_skips_the_rest(self) -> None:
        """A pin-only edit is reported; edited, exempt, unmoved and plain lines are not."""
        base_text = (
            f"See {cite(1, 1)} for it.\n"
            f"Both {cite(1, 1)} and {cite(9, 3)} apply.\n"
            f"Edited {cite(1, 1)} sentence.\n"
            f"{cite(1, 1)} unchanged line.\n"
            "no citation here\n"
        )
        head_text = (
            f"See {cite(1, 2)} for it.\n"
            f"Both {cite(1, 2)} and {cite(9, 3)} apply.\n"
            f"Rewritten {cite(1, 2)} sentence now.\n"
            f"{cite(1, 1)} unchanged line.\n"
            "no citation here\n"
        )
        base = self.commit(
            {
                ADR_PATH: adr(1, "old claim"),
                CITER: base_text,
                "plain.md": "nothing\n",
                OTHER_PATH: adr(1, "keep", f"- **rev 1** — pins {cite(1, 1)}.\n"),
            }
        )
        head = self.commit(
            {
                ADR_PATH: adr(2, "new claim"),
                CITER: head_text,
                OTHER_PATH: adr(1, "keep", f"- **rev 1** — pins {cite(1, 2)}.\n"),
            }
        )
        problems: list[str] = []
        moved, _ = self.script.revved(base, head, problems)
        work, unreadable = self.script.pin_only(base, head, moved, problems)
        assert problems == []
        assert unreadable == []
        assert work == {
            "0001": [
                (CITER, 1, f"See {cite(1, 2)} for it."),
                (CITER, 2, f"Both {cite(1, 2)} and {cite(9, 3)} apply."),
            ]
        }

    def test_pin_only_names_unreadable_files_and_count_mismatches(self) -> None:
        """Undecodable files are named; a line whose citation count differs is a problem."""
        base = self.commit({ADR_PATH: adr(1, "old"), CITER: f"{cite(1, 1)}\n", "bin.dat": b"\xff"})
        head = self.commit({ADR_PATH: adr(2, "new"), CITER: f"{cite(1)} rev ~\n", "bin.dat": b"\xfe"})
        problems: list[str] = []
        moved, _ = self.script.revved(base, head, problems)
        work, unreadable = self.script.pin_only(base, head, moved, problems)
        assert unreadable == [("bin.dat", "not decodable as text")]
        assert work == {"0001": []}
        assert len(problems) == 1
        assert "differ in count" in problems[0]

    def test_report_prints_each_section(self) -> None:
        """The report covers re-pinned, empty, administrative, unreadable and empty-total cases."""
        self.script.report(
            {"0001": (1, 2, "p1", "note"), "0003": (1, 2, "p3", None)},
            {"0002": (1, 2, "p2", None)},
            {"0001": [("f.md", 4, "text")], "0003": []},
            [("bin.dat", "not decodable as text")],
        )
        out = self.capsys.readouterr().out
        assert f"{cite(1, 1)} → 2, and its body moved with it — p1" in out
        assert "  note" in out
        assert "f.md:4: text" in out
        assert "no citation was re-pinned without its sentence being edited" in out
        assert f"{cite(2, 1)} → 2, body unchanged" in out
        assert "bin.dat: not decodable as text" in out
        assert "3 ADR(s) revved; 1 citation(s)" in out
        self.script.report({}, {}, {}, [])
        assert "no ADR revved between these trees" in self.capsys.readouterr().out

    def test_main_reports_a_sweep_over_explicit_refs(self) -> None:
        """Two refs produce the report and status 0."""
        base = self.commit({ADR_PATH: adr(1, "old claim"), CITER: f"See {cite(1, 1)} for it.\n"}, "base")
        head = self.commit({ADR_PATH: adr(2, "new claim"), CITER: f"See {cite(1, 2)} for it.\n"}, "head")
        assert self.script.main(["p", base, head]) == 0
        out = self.capsys.readouterr().out
        assert f"citations re-pinned between {base} and {head}:" in out
        assert f"docs/guide.md:1: See {cite(1, 2)} for it." in out

    def test_main_defaults_to_the_merge_base_and_the_worktree(self) -> None:
        """With no refs the worktree is read against the merge base."""
        self.commit({ADR_PATH: adr(1, "old claim"), CITER: f"See {cite(1, 1)} for it.\n"}, "base")
        put(self.repo, {ADR_PATH: adr(2, "new claim"), CITER: f"See {cite(1, 2)} for it.\n"})
        assert self.script.main(["p"]) == 0
        assert "and the worktree:" in self.capsys.readouterr().out
        put(self.repo, {CITER: None})
        assert self.script.main(["p"]) == 0
        assert "docs/guide.md: tracked, but no content at this tree" in self.capsys.readouterr().out

    def test_main_rejects_bad_input_with_status_two(self) -> None:
        """Too many arguments, no base and an unknown ref each fail with status 2."""
        assert self.script.main(["p", "a", "b", "c"]) == 2
        assert "usage" in self.capsys.readouterr().err
        assert self.script.main(["p"]) == 2
        assert "resolved nothing" in self.capsys.readouterr().err
        self.commit({"a.txt": "a"})
        assert self.script.main(["p", "HEAD", "nope"]) == 2
        assert "'nope' names no commit" in self.capsys.readouterr().err
        assert self.script.main(["p", "nope"]) == 2

    def test_main_fails_on_a_tree_with_no_adr(self) -> None:
        """A tree with no ADR is reported on stderr with status 2."""
        base = self.commit({"a.txt": "a"})
        assert self.script.main(["p", base, base]) == 2
        assert "no ADR declared a rev" in self.capsys.readouterr().err

    def test_run_as_a_script_exits_with_mains_status(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """Running the script as `__main__` exits with the status `main` returns.

        Args:
            monkeypatch: The pytest monkeypatch.
        """
        monkeypatch.setattr("sys.argv", ["p", "a", "b", "c"])
        with pytest.raises(SystemExit) as raised:
            load_script(PATH, "__main__")
        assert raised.value.code == 2
