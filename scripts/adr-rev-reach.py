#!/usr/bin/env python3
"""The citations a rev bump re-pinned without touching the sentence they hang off.

the `adrs` check of wise-ci's `check_adr_revs.py` holds every citation to its ADR's current rev, and says
in its own docstring that whether a citation pinning the current rev still means what the ADR says is
decided by nothing there. A sweep that rewrites `rev N` to `rev N+1` across the tree satisfies that
gate while re-deciding nothing, and the green result then certifies a reach that did not happen.

This enumerates the work that sweep leaves. It decides nothing about a claim and fails on no diff:
what it produces is a list of file, line and sentence for a reader to judge against what the rev
changed (`docs/CI.md` § *What is not gated here*).

Reported. For each ADR whose head rev moved between the base ref and the head tree, and whose body
outside its head-rev line and its *Revisions* section also changed: every line in the tracked set
that is identical across the two trees once every `rev N` token is masked, and different before
masking. That is a line whose sole edit was the pin. The tracked set is every file, not the Markdown
in it: it mirrors
[wise-ci's `adrs` check](https://github.com/WisewareOrg/wise-ci/tree/4bfd7577007fb574cfb88a498186b89bee06c7b8/wise_ci/adrs)'s
own population, not restated here, so a sweep reaches every file that gate reads. A file not decodable
as text at either tree is named in the output rather than passed over, with which of the two reasons
applies, since a shrunken population reported as a whole one is the failure this tool exists to
catch.

Not reported, each deliberately:

- A citing line the change also edited. The author had the sentence open; a sweep did not write it.
  Alignment comes from a difflib `equal` block over the masked lines, so an edited line falls out of
  the pairing rather than being tested and passed.
- Every citation of an ADR whose body did not move — a rev that only records its own text, or one
  whose only edit was re-pinning the ADRs it cites. Masking is applied to the body comparison for
  that second case, so a sweep does not cascade into the records it passes through.
- A citation whose pin did not move, which the `adrs` check fails on independently, and one added by
  the change, which is not a re-pin.
- A changelog line and its continuations in `docs/decisions/`, which pin a rev deliberately.

Not decidable here, and the reason this reports rather than fails: whether the claim survived. A rev
that does not touch what a citation asserts is legal and ordinary — most of a sweep is that — so a
gate failing every pin-only edit would fail closed on legal input, and the exemption list it would
grow is where a bypass gets spelled ([ADR 0011 rev 3](../docs/decisions/0011-requirement-or-convention.md)
routes a judgement obligation to review instead).

What this has been run against, in both directions: cases/adr-rev-reach-py.md
"""

import difflib
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DECISIONS = "docs/decisions"

ADR_FILE = re.compile(r"^(\d{4})-[a-z0-9-]+\.md$")
HEAD_REV = re.compile(r"^\*\*Rev:\*\* *(\d+) *$", re.M)
# The one accepted citation spelling, in prose and inside a link title alike; anything else is
# the `adrs` check's to reject, and a tree it has passed carries none.
CITATION = re.compile(r"\bADR (\d{4}) rev (\d+)\b")
REV_TOKEN = re.compile(r"\brev \d+\b")

SECTION = re.compile(r"^## +(.+?) *$")
CHANGELOG = re.compile(r"^- \*\*rev (\d+)\*\* — ")
CONTINUATION = re.compile(r"^ {2,}\S")


def fail(message: str) -> int:
    """Print a usage or setup error to stderr.

    Args:
        message: The text to report.

    Returns:
        The failing exit status, 2.
    """
    print(f"adr-rev-reach: {message}", file=sys.stderr)
    return 2


def git(*arguments: str) -> bytes:
    """Run git in the repository root.

    Args:
        *arguments: The git subcommand and its arguments.

    Returns:
        The command's stdout.
    """
    return subprocess.run(["git", *arguments], cwd=ROOT, capture_output=True, check=True).stdout


def default_base() -> str | None:
    """Find the merge base with `main`, which is the commit a branch's whole diff is read against.

    Returns:
        The merge-base commit, or None when git resolves none.
    """
    try:
        return git("merge-base", "main", "HEAD").decode().strip()
    except subprocess.CalledProcessError:
        return None


def resolved(ref: str | None) -> bool:
    """Check that a ref can be read as a tree, so it is reported by name rather than by a traceback.

    Args:
        ref: A git ref, or None for the worktree.

    Returns:
        True when the ref is None or names a commit.
    """
    if ref is None:
        return True
    try:
        git("rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}")
        return True
    except subprocess.CalledProcessError:
        return False


def listing(ref: str | None) -> list[str]:
    """List every tracked path at a ref, or in the worktree where the ref is None.

    Args:
        ref: A git ref, or None for the worktree.

    Returns:
        The tracked paths.
    """
    if ref is None:
        return [name.decode() for name in git("ls-files", "-z").split(b"\0") if name]
    return [name.decode() for name in git("ls-tree", "-r", "-z", "--name-only", ref).split(b"\0") if name]


def read(ref: str | None, path: str) -> tuple[str | None, str | None]:
    """Read one path's text at a ref as (text, why-not), the two reasons kept apart.

    A tracked path missing from disk and a tracked path holding bytes are different facts about the
    population, and the worktree reaches the first: `git ls-files` lists a file deleted but not yet
    staged, which a reader told it was undecodable would read as a wrong answer rather than a rebase.

    Args:
        ref: A git ref, or None for the worktree.
        path: The repository-relative path.

    Returns:
        `(text, None)` when the path decodes, otherwise `(None, reason)`.
    """
    try:
        raw = (ROOT / path).read_bytes() if ref is None else git("show", f"{ref}:{path}")
    except (OSError, subprocess.CalledProcessError):
        return None, "tracked, but no content at this tree"
    try:
        return raw.decode("utf-8"), None
    except UnicodeDecodeError:
        return None, "not decodable as text"


def masked(line: str) -> str:
    """Blank every rev pin in a line, so two spellings of one sentence compare equal.

    Args:
        line: One line of text.

    Returns:
        The line with each `rev N` replaced by `rev ~`.
    """
    return REV_TOKEN.sub("rev ~", line)


def revisions_lines(text: str) -> set[int]:
    """Find the changelog lines and their continuations in an ADR's *Revisions* section.

    Args:
        text: The ADR's text.

    Returns:
        The zero-based indices of those lines.
    """
    exempt, inside, entry = set(), False, False
    for index, line in enumerate(text.split("\n")):
        heading = SECTION.match(line)
        if heading:
            inside, entry = heading.group(1) == "Revisions", False
            continue
        if not inside:
            continue
        if CHANGELOG.match(line):
            entry = True
            exempt.add(index)
        elif entry and CONTINUATION.match(line):
            exempt.add(index)
        else:
            entry = False
    return exempt


def substance(text: str) -> str:
    """Return an ADR's text with what a rev necessarily rewrites removed, and its own pins masked.

    What is left is the part a citation of this ADR can be a claim about. The head rev line and the
    *Revisions* section move on every rev by construction, so comparing them would report every rev
    as substantive; masking the pins drops a sweep through this record's own citations, which is the
    change this tool exists to say nothing follows from.

    Args:
        text: The ADR's text.

    Returns:
        The text outside the head rev line and the *Revisions* section, with pins masked.
    """
    kept, inside = [], False
    for line in text.split("\n"):
        heading = SECTION.match(line)
        if heading:
            inside = heading.group(1) == "Revisions"
        if inside or HEAD_REV.match(line):
            continue
        kept.append(masked(line))
    return "\n".join(kept)


def latest_revision_line(text: str) -> str | None:
    """Find the changelog line for the head rev, which is what the bumper said the rev did.

    Args:
        text: The ADR's text.

    Returns:
        The line with its continuations joined, or None when the head rev is not exactly one or has no entry.
    """
    heads = HEAD_REV.findall(text)
    if len(heads) != 1:
        return None
    wanted, inside, collected = heads[0], False, []
    for line in text.split("\n"):
        heading = SECTION.match(line)
        if heading:
            if collected:
                break
            inside = heading.group(1) == "Revisions"
            continue
        if not inside:
            continue
        entry = CHANGELOG.match(line)
        if entry:
            if collected:
                break
            if entry.group(1) == wanted:
                collected.append(line)
        elif collected and CONTINUATION.match(line):
            collected.append(line.strip())
        elif collected:
            break
    return " ".join(collected) or None


def adrs(ref: str | None, problems: list[str]) -> dict[str, tuple[int, str, str, str]]:
    """Read each ADR at a ref, with the rev its head declares and its substantive text.

    Args:
        ref: A git ref, or None for the worktree.
        problems: Collects each unreadable ADR and each ADR without exactly one head rev.

    Returns:
        ADR number mapped to `(rev, substance, text, path)`.
    """
    found = {}
    for path in listing(ref):
        directory, _, name = path.rpartition("/")
        if directory != DECISIONS:
            continue
        number = ADR_FILE.match(name)
        if not number:
            continue
        text, why_not = read(ref, path)
        if text is None:
            problems.append(f"{path} at {ref or 'the worktree'}: {why_not}")
            continue
        heads = HEAD_REV.findall(text)
        if len(heads) != 1:
            problems.append(
                f"{path} declares {len(heads)} `**Rev:** N` lines at {ref or 'the worktree'}, "
                "expected 1 — the `adrs` check is what fails on this"
            )
            continue
        found[number.group(1)] = (int(heads[0]), substance(text), text, path)
    return found


def revved(base: str | None, head: str | None, problems: list[str]) -> tuple[dict[str, tuple], dict[str, tuple]]:
    """Find each ADR whose head rev moved, split on whether its substance moved with it.

    Args:
        base: The ref the diff is read against.
        head: The ref the diff is read to, or None for the worktree.
        problems: Collects each finding, including a ref with no ADR declaring a rev.

    Returns:
        Two mappings of ADR number to `(old rev, new rev, path, revision line)`: those whose body
        moved, and those whose body did not.
    """
    before, after = adrs(base, problems), adrs(head, problems)
    # The mirror of the `adrs` check's `check_adr_revs.py` guard, at both ends: a ref this read no
    # ADR from is a ref this tool has not read, and reporting no work over it is the same output
    # as a branch with none.
    for ref, population in ((base, before), (head, after)):
        if not population:
            problems.append(
                f"no ADR declared a rev at {ref or 'the worktree'} — the head format, that ref, or this parser is wrong"
            )
    substantive, administrative = {}, {}
    for number, (rev, body, text, path) in sorted(after.items()):
        if number not in before or before[number][0] == rev:
            continue
        entry = (before[number][0], rev, path, latest_revision_line(text))
        if before[number][1] == body:
            administrative[number] = entry
        else:
            substantive[number] = entry
    return substantive, administrative


def pin_only(
    base: str | None, head: str | None, moved: dict[str, tuple], problems: list[str]
) -> tuple[dict[str, list[tuple[str, int, str]]], list[tuple[str, str | None]]]:
    """Find every line whose sole edit was a pin of one of `moved`.

    Args:
        base: The ref the diff is read against.
        head: The ref the diff is read to, or None for the worktree.
        moved: The ADRs whose rev and body moved, keyed by number.
        problems: Collects each finding, including a line whose citation counts differ.

    Returns:
        A mapping of ADR number to `(path, line, text)` per re-pinned line, and the sorted
        `(path, reason)` of each file that could not be read at either tree.
    """
    work, unreadable = {number: [] for number in moved}, []
    if not moved:
        return work, unreadable
    at_head = set(listing(head))
    for path in sorted(at_head & set(listing(base))):
        (old, why_old), (new, why_new) = read(base, path), read(head, path)
        if old is None or new is None:
            # Named rather than skipped: the population this walks is the population
            # the `adrs` check holds to a rev, and a file dropped from it silently would shrink
            # the reach reported below without shrinking the sweep that produced it.
            unreadable.append((path, why_old or why_new))
            continue
        old_lines, new_lines = old.split("\n"), new.split("\n")
        if not CITATION.search(old) and not CITATION.search(new):
            continue
        exempt = revisions_lines(new) if path.startswith(f"{DECISIONS}/") else set()
        matcher = difflib.SequenceMatcher(
            None, [masked(line) for line in old_lines], [masked(line) for line in new_lines]
        )
        for tag, old_start, old_end, new_start, _ in matcher.get_opcodes():
            # Only an `equal` block: it is what makes the pairing sound, and it is exactly the
            # condition "the same sentence, whatever its pins". Every other opcode is a line the
            # change wrote.
            if tag != "equal":
                continue
            for offset in range(old_end - old_start):
                old_line = old_lines[old_start + offset]
                new_line = new_lines[new_start + offset]
                if old_line == new_line or new_start + offset in exempt:
                    continue
                was = CITATION.findall(old_line)
                is_now = CITATION.findall(new_line)
                if len(was) != len(is_now):
                    problems.append(
                        f"{path}:{new_start + offset + 1}: the citations on this line differ in "
                        "count while the line is otherwise identical — this parser is wrong"
                    )
                    continue
                for (number, before_rev), (_, after_rev) in zip(was, is_now, strict=True):
                    if before_rev != after_rev and number in work:
                        work[number].append((path, new_start + offset + 1, new_line.strip()))
    return work, sorted(unreadable)


def report(
    substantive: dict[str, tuple],
    administrative: dict[str, tuple],
    work: dict[str, list[tuple[str, int, str]]],
    unreadable: list[tuple[str, str | None]],
) -> None:
    """Print the re-pinned citations for a reader to judge, and the files left unjudged.

    Args:
        substantive: The revved ADRs whose body moved.
        administrative: The revved ADRs whose body did not move.
        work: The re-pinned lines per ADR number.
        unreadable: The `(path, reason)` of each file unjudged.
    """
    items = 0
    for number, (was, is_now, path, note) in substantive.items():
        lines = work[number]
        items += len(lines)
        print(f"\nADR {number} rev {was} → {is_now}, and its body moved with it — {path}")
        if note:
            print(f"  {note}")
        if not lines:
            print("  no citation was re-pinned without its sentence being edited")
            continue
        print("  re-pinned, sentence untouched — read each against the diff above:")
        for citing, line, text in lines:
            print(f"    {citing}:{line}: {text}")
    for number, (was, is_now, path, _) in administrative.items():
        print(
            f"\nADR {number} rev {was} → {is_now}, body unchanged — {path}\n"
            "  nothing to re-read: the rev rewrote no claim a citation can be about"
        )
    if unreadable:
        print("\ntracked but unjudged here, each with why:")
        for path, why_not in unreadable:
            print(f"  {path}: {why_not}")
    total = len(substantive) + len(administrative)
    print(
        f"\n{total} ADR(s) revved; {items} citation(s) re-pinned by a sweep and not otherwise read"
        if total
        else "\nno ADR revved between these trees; nothing to re-read"
    )


def main(argv: list[str]) -> int:
    """List the citations a rev bump re-pinned without touching their sentence.

    Args:
        argv: The command line, program name first, then an optional base ref and head ref.

    Returns:
        The process exit status: 0 on a report, 2 on bad input or an unreadable tree.
    """
    base = argv[1] if len(argv) > 1 else default_base()
    head = argv[2] if len(argv) > 2 else None
    if len(argv) > 3:
        return fail("usage: adr-rev-reach.py [<base-ref> [<head-ref>]]")
    if base is None:
        return fail("no base ref given and `git merge-base main HEAD` resolved nothing")
    for ref in (base, head):
        if not resolved(ref):
            return fail(f"{ref!r} names no commit")
    problems = []
    substantive, administrative = revved(base, head, problems)
    work, unreadable = pin_only(base, head, substantive, problems)
    if problems:
        for problem in sorted(problems):
            print(f"adr-rev-reach: {problem}", file=sys.stderr)
        return 2
    print(f"citations re-pinned between {base} and {head or 'the worktree'}:")
    report(substantive, administrative, work, unreadable)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
