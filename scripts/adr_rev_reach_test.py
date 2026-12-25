"""Tests for `adr-rev-reach.py`, run over throwaway git repositories."""

import importlib.util
import runpy
import subprocess
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "adr-rev-reach.py"


def _load() -> ModuleType:
    """Import the hyphen-named script by path.

    Returns:
        The imported module.
    """
    spec = importlib.util.spec_from_file_location("adr_rev_reach", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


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


@pytest.fixture
def mod(tmp_path: Path) -> ModuleType:
    """The script module pointed at an empty repository on branch `main`.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module with `ROOT` set to the repository.
    """
    git(tmp_path, "init", "-q", "-b", "main")
    module = _load()
    vars(module)["ROOT"] = tmp_path
    return module


def commit(repo: Path, files: dict[str, str | bytes | None], message: str) -> str:
    """Apply files, commit them and return the commit.

    Args:
        repo: The repository directory.
        files: The files to write or delete.
        message: The commit message.

    Returns:
        The new commit's id.
    """
    put(repo, files)
    git(repo, "add", "-A")
    git(repo, "commit", "-q", "--allow-empty", "-m", message)
    return subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=repo, check=True, capture_output=True, text=True
    ).stdout.strip()


ADR_PATH = "docs/decisions/0001-one.md"
OTHER_PATH = "docs/decisions/0002-two.md"
CITER = "docs/guide.md"


def test_fail_prints_and_returns_two(mod: ModuleType, capsys: pytest.CaptureFixture[str]) -> None:
    """A setup error is reported on stderr with status 2.

    Args:
        mod: The script module under test.
        capsys: The captured output.
    """
    assert mod.fail("boom") == 2
    assert "adr-rev-reach: boom" in capsys.readouterr().err


def test_default_base_is_merge_base_or_none(mod: ModuleType, tmp_path: Path) -> None:
    """The merge base with main is found once a commit exists, and is None before.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    assert mod.default_base() is None
    sha = commit(tmp_path, {"a.txt": "a"}, "one")
    assert mod.default_base() == sha


def test_resolved_distinguishes_refs(mod: ModuleType, tmp_path: Path) -> None:
    """None and a real commit resolve; an unknown ref does not.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    sha = commit(tmp_path, {"a.txt": "a"}, "one")
    assert mod.resolved(None)
    assert mod.resolved(sha)
    assert not mod.resolved("nope")


def test_listing_reads_worktree_and_ref(mod: ModuleType, tmp_path: Path) -> None:
    """The worktree listing is the index; a ref's listing is its tree.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    sha = commit(tmp_path, {"a.txt": "a"}, "one")
    put(tmp_path, {"b.txt": "b"})
    git(tmp_path, "add", "b.txt")
    assert mod.listing(None) == ["a.txt", "b.txt"]
    assert mod.listing(sha) == ["a.txt"]


def test_read_reports_each_reason(mod: ModuleType, tmp_path: Path) -> None:
    """Text decodes; binary and a missing path each name their own reason.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    sha = commit(tmp_path, {"t.txt": "text", "b.bin": b"\xff\xfe"}, "one")
    assert mod.read(None, "t.txt") == ("text", None)
    assert mod.read(sha, "t.txt") == ("text", None)
    assert mod.read(None, "b.bin") == (None, "not decodable as text")
    assert mod.read(sha, "missing") == (None, "tracked, but no content at this tree")


def test_masked_blanks_pins(mod: ModuleType) -> None:
    """Every rev pin is replaced by a placeholder.

    Args:
        mod: The script module under test.
    """
    assert mod.masked(f"{cite(1, 3)} and rev 12") == f"{cite(1)} rev ~ and rev ~"


def test_revisions_lines_cover_entries_and_continuations(mod: ModuleType) -> None:
    """Changelog entries and their continuations are exempt, other lines are not.

    Args:
        mod: The script module under test.
    """
    text = "## Decision\n- **rev 1** — x\n## Revisions\n\n- **rev 2** — a\n  more\nplain\n  stray\n- **rev 1** — b\n"
    assert mod.revisions_lines(text) == {4, 5, 8}


def test_substance_drops_head_and_revisions_and_masks(mod: ModuleType) -> None:
    """The head rev line and the Revisions section are removed and pins are masked.

    Args:
        mod: The script module under test.
    """
    text = adr(2, f"uses {cite(2, 4)}.")
    assert mod.substance(text) == f"# ADR\n\n\n## Decision\n\nuses {cite(2)} rev ~.\n"


def test_latest_revision_line_cases(mod: ModuleType) -> None:
    """The head rev's changelog line is found, joined and bounded.

    Args:
        mod: The script module under test.
    """
    joined = adr(2, "b", "- **rev 1** — old.\n- **rev 2** — new\n  more\n\n- **rev 0** — ancient\n")
    assert mod.latest_revision_line(joined) == "- **rev 2** — new more"
    assert mod.latest_revision_line("**Rev:** 1\n**Rev:** 2\n") is None
    assert mod.latest_revision_line(adr(3, "b", "- **rev 1** — old.\n")) is None
    assert mod.latest_revision_line("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\nnot indented\n") == "- **rev 1** — a"
    assert mod.latest_revision_line("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\n- **rev 0** — b\n") == (
        "- **rev 1** — a"
    )
    assert mod.latest_revision_line("**Rev:** 1\n\n## Revisions\n- **rev 1** — a\n## Next\n") == "- **rev 1** — a"
    assert mod.latest_revision_line("**Rev:** 1\n\nfree text\n## Revisions\n- **rev 2** — a\n") is None


def test_adrs_collects_and_reports_problems(mod: ModuleType, tmp_path: Path) -> None:
    """Valid ADRs are read; unreadable, headless and non-ADR files are handled.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    sha = commit(
        tmp_path,
        {
            ADR_PATH: adr(1, "b"),
            "docs/decisions/0003-bad.md": b"\xff\xfe",
            "docs/decisions/0004-two.md": "**Rev:** 1\n**Rev:** 2\n",
            "docs/decisions/README.md": "ignored",
            "docs/decisions/sub/0005-x.md": "ignored",
            "x.md": "ignored",
        },
        "one",
    )
    problems: list[str] = []
    found = mod.adrs(sha, problems)
    assert list(found) == ["0001"]
    assert found["0001"][0] == 1
    assert len(problems) == 2
    assert any("not decodable" in problem for problem in problems)
    assert any("declares 2" in problem and sha in problem for problem in problems)
    worktree: list[str] = []
    mod.adrs(None, worktree)
    assert any("the worktree" in problem for problem in worktree)


def test_revved_classifies_and_flags_empty_trees(mod: ModuleType, tmp_path: Path) -> None:
    """Moved ADRs split on body change; unchanged and new ones are skipped; an empty ref is a problem.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    base = commit(
        tmp_path,
        {
            ADR_PATH: adr(1, "old claim"),
            OTHER_PATH: adr(1, "same claim"),
            "docs/decisions/0004-four.md": adr(1, "static"),
        },
        "base",
    )
    head = commit(
        tmp_path,
        {
            ADR_PATH: adr(2, "new claim"),
            OTHER_PATH: adr(2, "same claim"),
            "docs/decisions/0003-three.md": adr(1, "added"),
        },
        "head",
    )
    problems: list[str] = []
    substantive, administrative = mod.revved(base, head, problems)
    assert problems == []
    assert list(substantive) == ["0001"]
    assert substantive["0001"] == (1, 2, ADR_PATH, "- **rev 2** — rev 2 note. continued here.")
    assert list(administrative) == ["0002"]
    empty = commit(
        tmp_path,
        {ADR_PATH: None, OTHER_PATH: None, "docs/decisions/0003-three.md": None, "docs/decisions/0004-four.md": None},
        "empty",
    )
    mod.revved(empty, None, problems)
    assert len(problems) == 2


def _swept_repo(tmp_path: Path, citing_head: str) -> tuple[str, str]:
    """Commit a base and a head where the first ADR moved its rev and body.

    Args:
        tmp_path: The repository directory.
        citing_head: The citing file's text at head.

    Returns:
        The base and head commits.
    """
    citing_base = f"See {cite(1, 1)} for it.\n"
    base = commit(tmp_path, {ADR_PATH: adr(1, "old claim"), CITER: citing_base}, "base")
    head = commit(tmp_path, {ADR_PATH: adr(2, "new claim"), CITER: citing_head}, "head")
    return base, head


def test_pin_only_with_nothing_moved(mod: ModuleType) -> None:
    """No moved ADR means no work and no tree walk.

    Args:
        mod: The script module under test.
    """
    assert mod.pin_only("a", "b", {}, []) == ({}, [])


def test_pin_only_finds_swept_lines_and_skips_the_rest(mod: ModuleType, tmp_path: Path) -> None:
    """A pin-only edit is reported; edited, exempt, unmoved and plain lines are not.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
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
    base = commit(
        tmp_path,
        {
            ADR_PATH: adr(1, "old claim"),
            CITER: base_text,
            "plain.md": "nothing\n",
            OTHER_PATH: adr(1, "keep", f"- **rev 1** — pins {cite(1, 1)}.\n"),
        },
        "base",
    )
    head = commit(
        tmp_path,
        {
            ADR_PATH: adr(2, "new claim"),
            CITER: head_text,
            OTHER_PATH: adr(1, "keep", f"- **rev 1** — pins {cite(1, 2)}.\n"),
        },
        "head",
    )
    problems: list[str] = []
    moved, _ = mod.revved(base, head, problems)
    work, unreadable = mod.pin_only(base, head, moved, problems)
    assert problems == []
    assert unreadable == []
    assert work == {
        "0001": [
            (CITER, 1, f"See {cite(1, 2)} for it."),
            (CITER, 2, f"Both {cite(1, 2)} and {cite(9, 3)} apply."),
        ]
    }


def test_pin_only_names_unreadable_files_and_count_mismatches(mod: ModuleType, tmp_path: Path) -> None:
    """Undecodable files are named; a line whose citation count differs is a problem.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
    """
    base = commit(
        tmp_path,
        {ADR_PATH: adr(1, "old"), CITER: f"{cite(1, 1)}\n", "bin.dat": b"\xff"},
        "base",
    )
    head = commit(
        tmp_path,
        {ADR_PATH: adr(2, "new"), CITER: f"{cite(1)} rev ~\n", "bin.dat": b"\xfe"},
        "head",
    )
    problems: list[str] = []
    moved, _ = mod.revved(base, head, problems)
    work, unreadable = mod.pin_only(base, head, moved, problems)
    assert unreadable == [("bin.dat", "not decodable as text")]
    assert work == {"0001": []}
    assert len(problems) == 1
    assert "differ in count" in problems[0]


def test_report_prints_each_section(mod: ModuleType, capsys: pytest.CaptureFixture[str]) -> None:
    """The report covers re-pinned, empty, administrative, unreadable and empty-total cases.

    Args:
        mod: The script module under test.
        capsys: The captured output.
    """
    mod.report(
        {"0001": (1, 2, "p1", "note"), "0003": (1, 2, "p3", None)},
        {"0002": (1, 2, "p2", None)},
        {"0001": [("f.md", 4, "text")], "0003": []},
        [("bin.dat", "not decodable as text")],
    )
    out = capsys.readouterr().out
    assert f"{cite(1, 1)} → 2, and its body moved with it — p1" in out
    assert "  note" in out
    assert "f.md:4: text" in out
    assert "no citation was re-pinned without its sentence being edited" in out
    assert f"{cite(2, 1)} → 2, body unchanged" in out
    assert "bin.dat: not decodable as text" in out
    assert "3 ADR(s) revved; 1 citation(s)" in out
    mod.report({}, {}, {}, [])
    assert "no ADR revved between these trees" in capsys.readouterr().out


def test_main_reports_a_sweep_over_explicit_refs(
    mod: ModuleType, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """Two refs produce the report and status 0.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    base, head = _swept_repo(tmp_path, f"See {cite(1, 2)} for it.\n")
    assert mod.main(["p", base, head]) == 0
    out = capsys.readouterr().out
    assert f"citations re-pinned between {base} and {head}:" in out
    assert f"docs/guide.md:1: See {cite(1, 2)} for it." in out


def test_main_defaults_to_merge_base_and_worktree(
    mod: ModuleType, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """With no refs the worktree is read against the merge base.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    commit(tmp_path, {ADR_PATH: adr(1, "old claim"), CITER: f"See {cite(1, 1)} for it.\n"}, "base")
    put(tmp_path, {ADR_PATH: adr(2, "new claim"), CITER: f"See {cite(1, 2)} for it.\n"})
    assert mod.main(["p"]) == 0
    assert "and the worktree:" in capsys.readouterr().out
    put(tmp_path, {CITER: None})
    assert mod.main(["p"]) == 0
    assert "docs/guide.md: tracked, but no content at this tree" in capsys.readouterr().out


def test_main_rejects_bad_input(mod: ModuleType, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Too many arguments, no base and an unknown ref each fail with status 2.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    assert mod.main(["p", "a", "b", "c"]) == 2
    assert "usage" in capsys.readouterr().err
    assert mod.main(["p"]) == 2
    assert "resolved nothing" in capsys.readouterr().err
    commit(tmp_path, {"a.txt": "a"}, "one")
    assert mod.main(["p", "HEAD", "nope"]) == 2
    assert "'nope' names no commit" in capsys.readouterr().err
    assert mod.main(["p", "nope"]) == 2


def test_main_fails_on_problems(mod: ModuleType, tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """A tree with no ADR is reported on stderr with status 2.

    Args:
        mod: The script module under test.
        tmp_path: The test's temporary directory.
        capsys: The captured output.
    """
    base = commit(tmp_path, {"a.txt": "a"}, "one")
    assert mod.main(["p", base, base]) == 2
    assert "no ADR declared a rev" in capsys.readouterr().err


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running the script as `__main__` exits with the status `main` returns.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr("sys.argv", ["p", "a", "b", "c"])
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 2
