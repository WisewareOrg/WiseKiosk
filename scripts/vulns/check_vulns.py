#!/usr/bin/env python3
"""Gate the built image's known vulnerabilities against the exception register.

What this asserts is docs/CI.md § *Image vulnerabilities* and § *The exception register*. Standard
library only, like every other plain-python check in the tree.

Trivy, from the pinned image below, scans the local Docker daemon's copy of the tag named by
`--image` at every severity: every reported vulnerability fails unless a register entry covers it, and
an empty or missing `FixedVersion` changes nothing.

Pass/fail is decided from the parsed JSON alone; the scanner's own exit status is not read.

The register (`--register`, default `.vulnerability-exceptions.json` at the repository root) is a
JSON list; each entry names exactly four fields — `advisory`, `no_fix_because`,
`no_alternative_because`, `review_by` — documented in docs/CI.md § *The exception register*. An
entry's `advisory` matches a finding by its `VulnerabilityID`. Every entry must be well-formed and
current (today <= review_by <= today+90 days, UTC), and an entry matching nothing Trivy reported is an
orphan. The complete finding list is always printed, suppressed findings included.

Usage: check_vulns.py --image TAG [--register FILE]

What this has been run against, in both directions: ../cases/check-vulns-image.md
"""

import argparse
import json
import subprocess
import sys
from datetime import date, timedelta
from pathlib import Path
from typing import Any, NoReturn

Finding = dict[str, Any]

ROOT = Path(__file__).resolve().parent.parent.parent

REGISTER_FIELDS = ("advisory", "no_fix_because", "no_alternative_because", "review_by")
REVIEW_WINDOW_DAYS = 90

TRIVY_IMAGE = "aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36"


def die(message: str) -> NoReturn:
    """Print a failure and exit 1.

    Args:
        message: The failure text.
    """
    print(f"check-vulns: {message}", file=sys.stderr)
    sys.exit(1)


def load_register(path: Path) -> list[Any]:
    """Read the raw JSON list at `path`.

    A register that cannot be read or does not parse as a JSON list is a failure, never an empty
    register — a check that could not ask the question must not report the clean answer.

    Args:
        path: The register file.

    Returns:
        The register's raw entries.
    """
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as error:
        die(f"register {path} could not be read: {error}")
    try:
        data = json.loads(text)
    except json.JSONDecodeError as error:
        die(f"register {path} does not parse as JSON: {error}")
    if not isinstance(data, list):
        die(f"register {path} must be a JSON list at the top level, got {type(data).__name__}")
    return data


def validate_entry(entry: object, index: int) -> tuple[bool, list[str]]:
    """Validate one raw register entry.

    A structurally broken entry (wrong type, missing or extra field) is reported and never examined
    further — reaching the value checks below would report on a field that only conditionally exists.

    Args:
        entry: The raw register entry.
        index: The entry's position in the register, for problem messages.

    Returns:
        Whether the entry is well-formed, and the problems found.
    """
    label = f"register entry #{index}"
    if not isinstance(entry, dict):
        return False, [f"{label} is not a JSON object"]

    keys = set(entry.keys())
    wanted = set(REGISTER_FIELDS)
    if keys != wanted:
        problems = []
        missing = sorted(wanted - keys)
        extra = sorted(keys - wanted)
        if missing:
            problems.append(f"{label} is missing field(s): {', '.join(missing)}")
        if extra:
            problems.append(f"{label} carries unexpected field(s): {', '.join(extra)}")
        return False, problems

    label = f"{label} ('{entry['advisory']}')" if isinstance(entry["advisory"], str) else label
    problems = []
    for field in ("advisory", "no_fix_because", "no_alternative_because"):
        if not isinstance(entry[field], str) or not entry[field].strip():
            problems.append(f"{label}: '{field}' must be a non-empty string")
    if not isinstance(entry["review_by"], str):
        problems.append(f"{label}: 'review_by' must be a string")
    else:
        try:
            date.fromisoformat(entry["review_by"])
        except ValueError:
            problems.append(f"{label}: 'review_by' ({entry['review_by']!r}) is not an ISO 8601 date")

    return (len(problems) == 0), problems


def currency_problem(entry: dict[str, Any], today: date) -> str | None:
    """Find the reason a well-formed entry is not a current exception today.

    Args:
        entry: A well-formed register entry.
        today: The date the review window is measured from.

    Returns:
        The reason, or None when the entry is current.
    """
    review_by = date.fromisoformat(entry["review_by"])
    label = f"register entry ('{entry['advisory']}')"
    if review_by < today:
        return f"{label}: review_by {review_by} has passed (today is {today})"
    limit = today + timedelta(days=REVIEW_WINDOW_DAYS)
    if review_by > limit:
        return f"{label}: review_by {review_by} is more than {REVIEW_WINDOW_DAYS} days out (limit {limit})"
    return None


def image_findings(tag: str) -> list[Finding]:
    """Build one record per `Results[].Vulnerabilities[]` entry Trivy reports against `tag`.

    An empty or missing `FixedVersion` is not read: an unfixed finding fails like any other, and only a
    register entry is relief.

    Args:
        tag: The local image tag to scan.

    Returns:
        The finding records.
    """
    result = subprocess.run(
        [
            "docker",
            "run",
            "--rm",
            "-v",
            "/var/run/docker.sock:/var/run/docker.sock",
            TRIVY_IMAGE,
            "image",
            "--format",
            "json",
            "--exit-code",
            "0",
            "--quiet",
            tag,
        ],
        capture_output=True,
        text=True,
    )
    try:
        report = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        die(f"trivy image --format json output does not parse: {error}\nstderr:\n{result.stderr}")

    records = []
    for entry in report.get("Results") or []:
        for vuln in entry.get("Vulnerabilities") or []:
            records.append(
                {
                    "id": vuln["VulnerabilityID"],
                    "package": f"{vuln['PkgName']} ({vuln.get('InstalledVersion', '(unknown)')})",
                    "severity": vuln.get("Severity", "(unknown)"),
                }
            )
    return records


def run(findings: list[Finding], register_entries: list[Any], today: date) -> list[str]:
    """Gate the findings against the register, and print the complete finding list.

    Args:
        findings: The finding records Trivy reported.
        register_entries: The raw register entries.
        today: The date entry currency is judged against.

    Returns:
        The problems found; empty when the gate passes.
    """
    problems = []
    registered = set()
    for index, raw in enumerate(register_entries):
        well_formed, entry_problems = validate_entry(raw, index)
        if not well_formed:
            problems.extend(entry_problems)
            continue
        currency = currency_problem(raw, today)
        if currency:
            problems.append(currency)
            continue
        registered.add(raw["advisory"])

    print(f"check-vulns (image): {len(findings)} finding(s) reported")
    for finding in sorted(findings, key=lambda f: f["id"]):
        covered = finding["id"] in registered
        print(
            f"  {finding['id']}  package={finding['package']}  severity={finding['severity']}  "
            f"register={'registered' if covered else 'unregistered'}"
        )
        if not covered:
            problems.append(f"{finding['id']} ({finding['package']}) is unregistered — trivy reports it")

    reported = {finding["id"] for finding in findings}
    problems.extend(
        f"register entry ('{advisory}') is an orphan — no finding this run reports matches it"
        for advisory in sorted(registered - reported)
    )
    return problems


def main() -> int:
    """Scan the image named on the command line and gate its findings against the register.

    Returns:
        The process exit status.
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", required=True)
    parser.add_argument("--register", default=str(ROOT / ".vulnerability-exceptions.json"))
    args = parser.parse_args()

    register_entries = load_register(Path(args.register))
    problems = run(image_findings(args.image), register_entries, date.today())

    if problems:
        print(f"check-vulns (image): {len(problems)} problem(s):", file=sys.stderr)
        for problem in problems:
            print("  " + problem, file=sys.stderr)
        return 1

    print("check-vulns (image): no unregistered finding, register clean")
    return 0


if __name__ == "__main__":
    sys.exit(main())
