"""Tests for scripts/vulns/check_vulns.py."""

import json
import runpy
import subprocess
import sys
from datetime import date
from importlib.util import module_from_spec, spec_from_file_location
from pathlib import Path
from types import ModuleType
from typing import Any

import pytest

SCRIPT = Path(__file__).resolve().parent / "check_vulns.py"
TODAY = date(2030, 1, 10)


def load() -> ModuleType:
    """Import the script afresh.

    Returns:
        The module.
    """
    spec = spec_from_file_location("vulns_mock_check_vulns", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


cv = load()


def mock_process(monkeypatch: pytest.MonkeyPatch, stdout: str, stderr: str = "") -> list[list[str]]:
    """Replace `subprocess.run` with one that answers a fixed output.

    Args:
        monkeypatch: The fixture to patch with.
        stdout: The standard output answered.
        stderr: The standard error answered.

    Returns:
        The commands run, in order.
    """
    calls: list[list[str]] = []

    def run(cmd: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.
            **_kwargs: The kwargs.

        Returns:
            The answer the mock gives.
        """
        calls.append(cmd)
        return subprocess.CompletedProcess(cmd, 0, stdout, stderr)

    monkeypatch.setattr(subprocess, "run", run)
    return calls


def entry(**changes: object) -> dict[str, Any]:
    """Build a well-formed register entry.

    Args:
        **changes: Fields to replace.

    Returns:
        The entry.
    """
    base = {
        "advisory": "GHSA-aaaa-bbbb-cccc",
        "scope": "npm",
        "no_fix_because": "none",
        "no_alternative_because": "none",
        "review_by": "2030-02-01",
    }
    base.update(changes)
    return base


def finding(**changes: object) -> dict[str, Any]:
    """Build a finding record.

    Args:
        **changes: Fields to replace.

    Returns:
        The finding.
    """
    base = {
        "primary_id": "GHSA-aaaa-bbbb-cccc",
        "aliases": [],
        "package": "p",
        "severity": "high",
        "first_party": False,
        "stdlib": False,
        "reachable": True,
    }
    base.update(changes)
    return base


# --- register ---


def test_die(capsys: pytest.CaptureFixture[str]) -> None:
    """`die` prints and exits 1.

    Args:
        capsys: The output capture.
    """
    with pytest.raises(SystemExit) as exit_info:
        cv.die("bad")
    assert exit_info.value.code == 1
    assert capsys.readouterr().err == "check-vulns: bad\n"


def test_load_register(tmp_path: Path) -> None:
    """A JSON list loads; an unreadable, unparseable or non-list register dies.

    Args:
        tmp_path: The temporary directory.
    """
    path = tmp_path / "r.json"
    path.write_text("[1]", encoding="utf-8")
    assert cv.load_register(path) == [1]
    with pytest.raises(SystemExit):
        cv.load_register(tmp_path / "absent.json")
    path.write_text("nope", encoding="utf-8")
    with pytest.raises(SystemExit):
        cv.load_register(path)
    path.write_text("{}", encoding="utf-8")
    with pytest.raises(SystemExit):
        cv.load_register(path)


def test_validate_entry_well_formed() -> None:
    """A complete entry is well-formed."""
    assert cv.validate_entry(entry(), 0) == (True, [])


def test_validate_entry_not_an_object() -> None:
    """A non-object entry is reported."""
    assert cv.validate_entry([], 3) == (False, ["register entry #3 is not a JSON object"])


def test_validate_entry_fields() -> None:
    """Missing and extra fields are reported and stop the examination."""
    missing = entry()
    del missing["scope"]
    ok, problems = cv.validate_entry(missing, 0)
    assert not ok
    assert problems == ["register entry #0 is missing field(s): scope"]
    ok, problems = cv.validate_entry(entry(extra=1), 0)
    assert problems == ["register entry #0 carries unexpected field(s): extra"]
    both = missing | {"extra": 1}
    assert len(cv.validate_entry(both, 0)[1]) == 2


def test_validate_entry_values() -> None:
    """Each wrong value is reported, naming the advisory when it is a string."""
    ok, problems = cv.validate_entry(entry(advisory=" ", scope="x", no_fix_because=1, review_by="soon"), 0)
    assert not ok
    assert len(problems) == 4
    assert "'advisory' must be a non-empty string" in problems[0]
    assert "register entry #0 (' ')" in problems[0]
    assert "'scope' must be one of" in problems[2]
    assert "not an ISO 8601 date" in problems[3]
    ok, problems = cv.validate_entry(entry(advisory=1, scope=2, review_by=3), 0)
    assert "register entry #0: 'advisory'" in problems[0]
    assert "'review_by' must be a string" in problems[2]


def test_currency_problem() -> None:
    """An entry is current inside the window only."""
    assert cv.currency_problem(entry(review_by="2030-01-10"), TODAY) is None
    assert cv.currency_problem(entry(review_by="2030-04-10"), TODAY) is None
    assert "has passed" in cv.currency_problem(entry(review_by="2030-01-09"), TODAY)
    assert "more than 90 days out" in cv.currency_problem(entry(review_by="2030-04-11"), TODAY)


def test_matches_and_readable_scope() -> None:
    """An advisory matches the primary id or an alias; scope reading is defensive."""
    assert cv.matches(entry(advisory="A"), "A", [])
    assert cv.matches(entry(advisory="B"), "A", ["B"])
    assert not cv.matches(entry(advisory="C"), "A", ["B"])
    assert cv.readable_scope({"scope": "go"}) == "go"
    assert cv.readable_scope({"scope": 1}) is None
    assert cv.readable_scope([]) is None


# --- go ---


def test_read_go_module(tmp_path: Path) -> None:
    """The module path is read; a go.mod without one dies.

    Args:
        tmp_path: The temporary directory.
    """
    (tmp_path / "go.mod").write_text("module example.test/m\n", encoding="utf-8")
    assert cv.read_go_module(tmp_path) == "example.test/m"
    (tmp_path / "go.mod").write_text("go 1.24\n", encoding="utf-8")
    with pytest.raises(SystemExit):
        cv.read_go_module(tmp_path)


def test_govulncheck_objects(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Concatenated, pretty-printed objects decode, with whitespace between and after.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    calls = mock_process(monkeypatch, '  {"config": {\n"a": 1}}\n\n{"osv": {}}  \n')
    assert cv.govulncheck_objects(tmp_path) == [{"config": {"a": 1}}, {"osv": {}}]
    assert calls[0][:5] == ["go", "-C", str(tmp_path), "tool", "govulncheck"]


def test_govulncheck_objects_failures(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Unparseable output and output with no config message die.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    mock_process(monkeypatch, "not json")
    with pytest.raises(SystemExit):
        cv.govulncheck_objects(tmp_path)
    mock_process(monkeypatch, '{"osv": {}}')
    with pytest.raises(SystemExit):
        cv.govulncheck_objects(tmp_path)


def test_go_findings(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Each OSV id becomes one record with first-party, stdlib and reachability read from the stream.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    (tmp_path / "go.mod").write_text("module example.test/m\n", encoding="utf-8")
    objects = [
        {"config": {}},
        {"osv": {"id": "GO-1", "aliases": ["CVE-1"], "affected": [{"package": {"name": "example.test/m/sub"}}]}},
        {"osv": {"id": "GO-2", "affected": [{"package": {"name": "stdlib"}}, {}]}},
        {"osv": {"id": "GO-3", "affected": [{"package": {"name": "example.test/m"}}]}},
        {"finding": {"osv": "GO-1", "trace": [{}, {}]}},
        {"finding": {"osv": "GO-1", "trace": [{}]}},
        {"finding": {"osv": "GO-2", "trace": [{}]}},
        {"finding": {"osv": "GO-9"}},
        {"finding": {"osv": "GO-3", "trace": []}},
    ]
    monkeypatch.setattr(cv, "govulncheck_objects", lambda _dir: objects)
    records = {record["primary_id"]: record for record in cv.go_findings(tmp_path)}
    assert records["GO-1"]["first_party"] is True
    assert records["GO-1"]["reachable"] is True
    assert records["GO-1"]["aliases"] == ["CVE-1"]
    assert records["GO-2"]["stdlib"] is True
    assert records["GO-2"]["package"] == "stdlib, "
    assert records["GO-2"]["reachable"] is False
    assert records["GO-3"]["first_party"] is True
    assert records["GO-9"]["package"] == "(unknown)"


# --- npm ---


def test_read_npm_package_name(tmp_path: Path) -> None:
    """The package name is read; a missing or empty one dies.

    Args:
        tmp_path: The temporary directory.
    """
    (tmp_path / "package.json").write_text('{"name": "app"}', encoding="utf-8")
    assert cv.read_npm_package_name(tmp_path) == "app"
    (tmp_path / "package.json").write_text('{"name": ""}', encoding="utf-8")
    with pytest.raises(SystemExit):
        cv.read_npm_package_name(tmp_path)
    (tmp_path / "package.json").write_text("{}", encoding="utf-8")
    with pytest.raises(SystemExit):
        cv.read_npm_package_name(tmp_path)


def test_npm_findings(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Advisory objects become records; string via-entries are skipped.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    (tmp_path / "package.json").write_text('{"name": "app"}', encoding="utf-8")
    report = {
        "vulnerabilities": {
            "dep": {"via": ["other", {"url": "https://github.com/advisories/GHSA-aaaa-bbbb-cccc", "severity": "low"}]},
            "app": {"via": [{"url": "https://github.com/advisories/GHSA-dddd-eeee-ffff"}]},
        }
    }
    calls = mock_process(monkeypatch, json.dumps(report))
    records = cv.npm_findings(tmp_path)
    assert calls[0][:3] == ["npm", "--prefix", str(tmp_path)]
    assert records[0]["primary_id"] == "GHSA-aaaa-bbbb-cccc"
    assert records[0]["severity"] == "low"
    assert records[0]["first_party"] is False
    assert records[1]["severity"] == "(unknown)"
    assert records[1]["first_party"] is True


def test_npm_findings_clean_report(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A report with no vulnerabilities yields none.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    (tmp_path / "package.json").write_text('{"name": "app"}', encoding="utf-8")
    mock_process(monkeypatch, "{}")
    assert cv.npm_findings(tmp_path) == []


def test_npm_findings_failures(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Unparseable output and an advisory url without a GHSA id die.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    (tmp_path / "package.json").write_text('{"name": "app"}', encoding="utf-8")
    mock_process(monkeypatch, "nope")
    with pytest.raises(SystemExit):
        cv.npm_findings(tmp_path)
    mock_process(monkeypatch, json.dumps({"vulnerabilities": {"dep": {"via": [{}]}}}))
    with pytest.raises(SystemExit):
        cv.npm_findings(tmp_path)


# --- image ---


def test_image_findings(monkeypatch: pytest.MonkeyPatch) -> None:
    """Each Trivy vulnerability becomes a record; missing lists are empty.

    Args:
        monkeypatch: The fixture to patch with.
    """
    report = {
        "Results": [
            {
                "Vulnerabilities": [
                    {"VulnerabilityID": "CVE-1", "PkgName": "libc", "InstalledVersion": "1", "Severity": "HIGH"}
                ]
            },
            {"Vulnerabilities": [{"VulnerabilityID": "CVE-2", "PkgName": "zlib"}]},
            {},
        ]
    }
    calls = mock_process(monkeypatch, json.dumps(report))
    records = cv.image_findings("img:tag")
    assert calls[0][-1] == "img:tag"
    assert [record["package"] for record in records] == ["libc (1)", "zlib ((unknown))"]
    assert records[0]["severity"] == "HIGH"
    assert records[1]["severity"] == "(unknown)"
    mock_process(monkeypatch, json.dumps({"Results": None}))
    assert cv.image_findings("img:tag") == []


def test_image_findings_unparseable(monkeypatch: pytest.MonkeyPatch) -> None:
    """Unparseable Trivy output dies.

    Args:
        monkeypatch: The fixture to patch with.
    """
    mock_process(monkeypatch, "nope")
    with pytest.raises(SystemExit):
        cv.image_findings("img:tag")


# --- gate ---


def test_no_exception_reason() -> None:
    """First-party and stdlib findings have no exception path."""
    assert "first-party" in cv.no_exception_reason(finding(first_party=True))
    assert "standard-library" in cv.no_exception_reason(finding(stdlib=True))
    assert cv.no_exception_reason(finding()) is None
    without_stdlib = finding()
    del without_stdlib["stdlib"]
    assert cv.no_exception_reason(without_stdlib) is None


def gate(scope: str, findings: list[dict[str, Any]], entries: list[Any]) -> list[str]:
    """Run the gate for a fixed date.

    Args:
        scope: The scope checked.
        findings: The findings.
        entries: The raw register entries.

    Returns:
        The problems.
    """
    return cv.run(scope, findings, entries, TODAY)


def test_gate_clean_and_registered() -> None:
    """A registered finding passes; a go finding not reaching a symbol passes unregistered."""
    assert gate("npm", [finding()], [entry()]) == []
    assert gate("go", [finding(reachable=False)], []) == []


def test_gate_unregistered_reasons() -> None:
    """Each scope names why an unregistered finding fails."""
    assert "trace reaches a called symbol" in gate("go", [finding()], [])[0]
    assert "npm audit reports it" in gate("npm", [finding()], [])[0]
    assert "trivy reports it" in gate("image", [finding()], [])[0]
    assert "and it is first-party" in gate("npm", [finding(first_party=True)], [])[0]


def test_gate_blocked_finding_with_entry() -> None:
    """An entry covering a finding with no exception path is refused, and does not count as an orphan."""
    problems = gate("npm", [finding(first_party=True)], [entry()])
    assert len(problems) == 2
    assert "matches a finding with no exception path" in problems[0]
    assert "is unregistered" in problems[1]


def test_gate_entry_routing() -> None:
    """Unroutable entries fail every scope, other scopes' are skipped, and invalid ones are reported."""
    unroutable = {"scope": "elsewhere"}
    problems = gate("npm", [], [unroutable, entry(scope="go"), {"scope": "npm"}, entry(review_by="2020-01-01")])
    assert len(problems) == 3
    assert "missing field(s)" in problems[0] or "unexpected" in problems[0]
    assert "is missing field(s)" in problems[1]
    assert "has passed" in problems[2]


def test_gate_orphan() -> None:
    """A current entry matching no finding is an orphan."""
    assert "is an orphan" in gate("npm", [], [entry()])[0]


def test_report_findings(capsys: pytest.CaptureFixture[str]) -> None:
    """Every finding prints with its reachability and register status.

    Args:
        capsys: The output capture.
    """
    findings = [
        finding(primary_id="B", reachable=False, severity=None),
        finding(primary_id="A", first_party=True),
        finding(primary_id="C", aliases=["X"]),
    ]
    cv.report_findings("go", findings, [entry(advisory="X")])
    out = capsys.readouterr().out.splitlines()
    assert out[0] == "check-vulns (go): 3 finding(s) reported"
    assert "A  package=p" in out[1]
    assert "first-party" in out[1]
    assert "reachability=informational (not called)" in out[2]
    assert "severity=n/a" in out[2]
    assert "register=registered (X)" in out[3]
    cv.report_findings("npm", [finding()], [])
    assert "reachability=n/a  register=unregistered" in capsys.readouterr().out


# --- main ---


def run_main(monkeypatch: pytest.MonkeyPatch, *argv: str) -> int:
    """Run `main` with the given arguments.

    Args:
        monkeypatch: The fixture to patch with.
        *argv: The command-line arguments after the program name.

    Returns:
        The exit status.
    """
    monkeypatch.setattr(sys, "argv", ["check_vulns.py", *argv])
    return cv.main()


def test_main_image_needs_tag(monkeypatch: pytest.MonkeyPatch) -> None:
    """The image scope without `--image` dies.

    Args:
        monkeypatch: The fixture to patch with.
    """
    with pytest.raises(SystemExit):
        run_main(monkeypatch, "--scope", "image")


@pytest.mark.parametrize(
    ("scope", "scanner", "extra"),
    [("go", "go_findings", []), ("npm", "npm_findings", []), ("image", "image_findings", ["--image", "t"])],
)
def test_main_scopes(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
    capsys: pytest.CaptureFixture[str],
    scope: str,
    scanner: str,
    extra: list[str],
) -> None:
    """Each scope runs its scanner and a clean result returns 0.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
        scope: The scope under test.
        scanner: The scanner function's name.
        extra: The extra command-line arguments.
    """
    register = tmp_path / "r.json"
    register.write_text("[]", encoding="utf-8")
    monkeypatch.setattr(cv, scanner, lambda _arg: [])
    assert run_main(monkeypatch, "--scope", scope, "--register", str(register), *extra) == 0
    assert f"check-vulns ({scope}): no unregistered or first-party finding, register clean" in capsys.readouterr().out


def test_main_reports_problems(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A problem prints and returns 1.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """
    register = tmp_path / "r.json"
    register.write_text("[]", encoding="utf-8")
    monkeypatch.setattr(cv, "npm_findings", lambda _arg: [finding()])
    assert run_main(monkeypatch, "--scope", "npm", "--register", str(register)) == 1
    assert "check-vulns (npm): 1 problem(s):" in capsys.readouterr().err


def test_main_entry(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Run as a script, the exit status is `main`'s.

    Args:
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    register = tmp_path / "r.json"
    register.write_text("[]", encoding="utf-8")
    (tmp_path / "package.json").write_text('{"name": "app"}', encoding="utf-8")
    mock_process(monkeypatch, "{}")
    monkeypatch.setattr(
        sys, "argv", ["check_vulns.py", "--scope", "npm", "--npm-dir", str(tmp_path), "--register", str(register)]
    )
    with pytest.raises(SystemExit) as exit_info:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert exit_info.value.code == 0
