"""Tests for scripts/publish/verify_release.py."""

import base64
import json
import subprocess
import sys
from pathlib import Path
from types import ModuleType
from typing import Any

import pytest
from publish_mock import ProcessRouter, load_script, run_script_as_main

AMD = {"digest": "sha256:a", "platform": "linux/amd64"}
ARM = {"digest": "sha256:b", "platform": "linux/arm64"}
DIGEST = "sha256:abc"
COMMIT = "c0ffee"
OK = (0, "", "")


@pytest.fixture
def rel() -> ModuleType:
    """Load the script.

    Returns:
        The module.
    """
    return load_script("verify_release")


def mock_children(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, children: list[dict[str, str]] | None) -> None:
    """Replace `read_children`.

    Args:
        rel: The loaded module.
        monkeypatch: The fixture to patch with.
        children: The children returned, or None to raise `CheckError`.
    """

    def read(_ref: str, _digest: str) -> list[dict[str, str]]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            _digest: The digest.

        Returns:
            The answer the mock gives.
        """
        if children is None:
            raise rel.CheckError("unreadable")
        return children

    monkeypatch.setattr(rel, "read_children", read)


def test_fail_and_run(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """`fail` appends and `run` captures text.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    problems: list[str] = []
    rel.fail(problems, "m")
    assert problems == ["m"]
    router = ProcessRouter(lambda _cmd: (0, "out", ""))
    monkeypatch.setattr(rel.subprocess, "run", router)
    assert rel.run(["x"]).stdout == "out"


def test_cosign_verify(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """The status and both streams come back.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    router = ProcessRouter(lambda _cmd: (2, "o", "e"))
    monkeypatch.setattr(rel.subprocess, "run", router)
    assert rel.cosign_verify("t", "re") == (2, "oe")
    assert router.calls[0][-1] == "t"
    assert "re" in router.calls[0]


# --- signature ---


def test_signature_unreadable(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """An unreadable index is one problem.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_children(rel, monkeypatch, None)
    problems: list[str] = []
    rel.step_signature("r", DIGEST, problems)
    assert problems == ["unreadable"]


def signature_router(index_ok: bool, negative: tuple[int, str]) -> ProcessRouter:
    """Build a cosign mock.

    Args:
        index_ok: Whether the real-identity verifications succeed.
        negative: The (status, output) of the wrong-identity verification.

    Returns:
        The router.
    """

    def answer(cmd: list[str]) -> tuple[int, str, str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.

        Returns:
            The answer the mock gives.
        """
        if "^https://example\\.invalid/" in cmd:
            return negative[0], "", negative[1]
        return (0, "", "") if index_ok else (1, "", "bad sig")

    return ProcessRouter(answer)


def test_signature_passes(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Valid signatures and a refused wrong identity pass.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_children(rel, monkeypatch, [AMD])
    router = signature_router(True, (1, "no matching CertificateIdentity found"))
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_signature("r", DIGEST, problems)
    assert problems == []
    assert len(router.calls) == 3


def test_signature_failures(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """No child, a bad signature and an accepted wrong identity are each recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_children(rel, monkeypatch, [])
    monkeypatch.setattr(rel.subprocess, "run", signature_router(False, (0, "")))
    problems: list[str] = []
    rel.step_signature("r", DIGEST, problems)
    assert problems[0] == "signature: no platform child to check"
    assert "did not verify: bad sig" in problems[1]
    assert "accepted a wrong identity" in problems[2]


def test_signature_wrong_refusal_reason(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A refusal for another reason is recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_children(rel, monkeypatch, [AMD])
    monkeypatch.setattr(rel.subprocess, "run", signature_router(True, (1, "network down")))
    problems: list[str] = []
    rel.step_signature("r", DIGEST, problems)
    assert problems == ["signature: refused for an unexpected reason: network down"]


# --- provenance ---


def test_gh_attestation_verify_flags(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """The optional flags are appended.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    router = ProcessRouter(lambda _cmd: (0, "o", "e"))
    monkeypatch.setattr(rel.subprocess, "run", router)
    assert rel.gh_attestation_verify("t", "w") == (0, "o", "e")
    assert "--bundle-from-oci" not in router.calls[0]
    assert "--format" not in router.calls[0]
    rel.gh_attestation_verify("t", "w", bundle_from_oci=True, as_json=True)
    assert router.calls[1][-3:] == ["--bundle-from-oci", "--format", "json"]


def entry(**certificate: str) -> dict[str, Any]:
    """Build a provenance entry that passes unless a certificate field is overridden.

    Args:
        **certificate: Certificate fields to override.

    Returns:
        The entry.
    """
    cert = {
        "buildSignerURI": "https://github.com/WisewareOrg/WiseKiosk/.github/workflows/publish.yml@refs/tags/v1",
        "sourceRepositoryURI": "https://github.com/WisewareOrg/WiseKiosk",
        "sourceRepositoryDigest": COMMIT,
    }
    cert.update(certificate)
    return {
        "verificationResult": {
            "statement": {
                "subject": [{"digest": {"sha256": "abc"}}],
                "predicateType": "https://slsa.dev/provenance/v1",
            },
            "signature": {"certificate": cert},
        }
    }


def test_provenance_fields_pass(rel: ModuleType) -> None:
    """A matching entry records nothing.

    Args:
        rel: The loaded script module.
    """
    problems: list[str] = []
    rel.check_provenance_fields([entry()], DIGEST, COMMIT, problems)
    assert problems == []


def test_provenance_fields_count(rel: ModuleType) -> None:
    """Other than one entry is a problem.

    Args:
        rel: The loaded script module.
    """
    problems: list[str] = []
    rel.check_provenance_fields([], DIGEST, COMMIT, problems)
    assert "expected exactly one attestation entry, got 0" in problems[0]


def test_provenance_fields_every_mismatch(rel: ModuleType) -> None:
    """Each wrong field is recorded; an empty entry reads as all wrong.

    Args:
        rel: The loaded script module.
    """
    bad = entry(buildSignerURI="x", sourceRepositoryURI="y", sourceRepositoryDigest="z")
    bad["verificationResult"]["statement"] = {"subject": [{"digest": {"sha256": "no"}}], "predicateType": "t"}
    problems: list[str] = []
    rel.check_provenance_fields([bad], DIGEST, COMMIT, problems)
    assert len(problems) == 5
    problems.clear()
    rel.check_provenance_fields([{}], DIGEST, COMMIT, problems)
    assert len(problems) == 5


def test_negative_manifest_unknown(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Refusal with the manifest-unknown text passes; acceptance and other refusals are problems.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    problems: list[str] = []
    for result in [(1, "", "MANIFEST_UNKNOWN: manifest unknown"), (0, "", ""), (1, "", "other")]:
        monkeypatch.setattr(rel.subprocess, "run", ProcessRouter(lambda _cmd, r=result: r))
        rel.verify_negative_manifest_unknown(problems, "lbl", "t", "w")
    assert len(problems) == 2
    assert "accepted, expected refusal" in problems[0]
    assert "refused for an unexpected reason: other" in problems[1]


def test_negative_no_json_success(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Silent refusal passes; acceptance and refusal with stdout are problems.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    problems: list[str] = []
    for result in [(1, "", "e"), (0, "", ""), (1, "printed", "e")]:
        monkeypatch.setattr(rel.subprocess, "run", ProcessRouter(lambda _cmd, r=result: r))
        rel.verify_negative_no_json_success(problems, "lbl", "t", "w")
    assert len(problems) == 2
    assert "accepted, expected refusal" in problems[0]
    assert "printed to stdout: printed" in problems[1]


def provenance_router(
    primary: tuple[int, str, str],
    wrong_signer: tuple[int, str, str],
    flipped: tuple[int, str, str],
    bundle: tuple[int, str, str],
) -> ProcessRouter:
    """Build a `gh attestation verify` mock keyed by the call's flags.

    Args:
        primary: The answer to the plain JSON verification.
        wrong_signer: The answer when the checks workflow is the signer.
        flipped: The answer when the digest is reversed.
        bundle: The answer when the bundle is read from the registry.

    Returns:
        The router.
    """

    def answer(cmd: list[str]) -> tuple[int, str, str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.

        Returns:
            The answer the mock gives.
        """
        if "--bundle-from-oci" in cmd:
            return bundle
        if cmd[3].endswith("cba"):
            return flipped
        if any(part.endswith("checks.yml") for part in cmd):
            return wrong_signer
        return primary

    return ProcessRouter(answer)


def test_provenance_passes(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A verified bundle and the three refusals pass.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    router = provenance_router(
        (0, json.dumps([entry()]), ""),
        (1, "", "e"),
        (1, "", "MANIFEST_UNKNOWN: manifest unknown"),
        OK,
    )
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_provenance("r", DIGEST, COMMIT, problems)
    assert problems == []
    assert len(router.calls) == 4


def test_provenance_failures(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A failed verification and a failed registry copy are recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    router = provenance_router(
        (1, "so", ""), (1, "", "e"), (1, "", "MANIFEST_UNKNOWN: manifest unknown"), (1, "", "be")
    )
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_provenance("r", DIGEST, COMMIT, problems)
    assert "gh attestation verify failed: so" in problems[0]
    assert "(--bundle-from-oci) did not verify: be" in problems[1]


def test_provenance_not_json(rel: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Unparseable JSON output is recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    router = provenance_router((0, "nope", ""), (1, "", "e"), (1, "", "MANIFEST_UNKNOWN: manifest unknown"), OK)
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_provenance("r", DIGEST, COMMIT, problems)
    assert "did not parse as JSON" in problems[0]


# --- sbom ---


def test_purl_helpers(rel: ModuleType) -> None:
    """Qualifiers and purls are read, or absent.

    Args:
        rel: The loaded script module.
    """
    assert rel.purl_qualifier("pkg:x?arch=amd64&distro=debian-12", "distro") == "debian-12"
    assert rel.purl_qualifier("pkg:x", "distro") is None
    assert rel.purl_qualifier(None, "distro") is None
    package = {"externalRefs": [{"referenceType": "other"}, {"referenceType": "purl", "referenceLocator": "p"}]}
    assert rel.package_purl(package) == "p"
    assert rel.package_purl({}) is None


def envelope(predicate: dict[str, Any], pad: bool = True) -> str:
    """Build a DSSE envelope line.

    Args:
        predicate: The SPDX predicate.
        pad: Whether the payload keeps its base64 padding.

    Returns:
        The envelope as one JSON line.
    """
    payload = base64.b64encode(json.dumps({"predicate": predicate}).encode()).decode()
    return json.dumps({"payload": payload if pad else payload.rstrip("=")})


def test_extract_predicate(rel: ModuleType) -> None:
    """The predicate decodes with or without padding.

    Args:
        rel: The loaded script module.
    """
    assert rel.extract_predicate(envelope({"a": 1})) == {"a": 1}
    assert rel.extract_predicate(envelope({"a": 1}, pad=False)) == {"a": 1}


def test_go_module_name(rel: ModuleType, tmp_path: Path) -> None:
    """The module line is read, or absent.

    Args:
        rel: The loaded script module.
        tmp_path: The temporary directory.
    """
    rel.__dict__["ROOT"] = tmp_path
    (tmp_path / "backend").mkdir()
    (tmp_path / "backend" / "go.mod").write_text("module example.test/m\n", encoding="utf-8")
    assert rel.go_module_name() == "example.test/m"
    (tmp_path / "backend" / "go.mod").write_text("go 1.24\n", encoding="utf-8")
    assert rel.go_module_name() is None


def test_dockerfile_final_from(rel: ModuleType, tmp_path: Path) -> None:
    """The last FROM's name and tag are read.

    Args:
        rel: The loaded script module.
        tmp_path: The temporary directory.
    """
    rel.__dict__["ROOT"] = tmp_path
    dockerfile = tmp_path / "Dockerfile"
    dockerfile.write_text("FROM a:1 AS build\nFROM debian:12@sha256:xyz\n", encoding="utf-8")
    assert rel.dockerfile_final_from() == ("debian", "12")
    dockerfile.write_text("FROM scratch\n", encoding="utf-8")
    assert rel.dockerfile_final_from() == ("scratch", None)
    dockerfile.write_text("# nothing\n", encoding="utf-8")
    assert rel.dockerfile_final_from() == (None, None)


def sbom_predicate(**changes: object) -> dict[str, Any]:
    """Build an SBOM predicate that passes `check_sbom_content` unless changed.

    Args:
        **changes: Top-level or package fields to replace; `packages` replaces the list.

    Returns:
        The predicate.
    """
    predicate = {
        "spdxVersion": "SPDX-2.3",
        "packages": [
            {"name": "example.test/m"},
            {
                "name": "libc",
                "externalRefs": [{"referenceType": "purl", "referenceLocator": "pkg:deb/x?distro=debian-12.5"}],
            },
            {
                "name": "img",
                "primaryPackagePurpose": "CONTAINER",
                "versionInfo": AMD["digest"],
                "externalRefs": [{"referenceType": "purl", "referenceLocator": "pkg:oci/x?arch=amd64"}],
            },
        ],
    }
    predicate.update(changes)
    return predicate


def sbom_problems(
    rel: ModuleType, predicate: dict[str, Any], name: str | None = "debian", tag: str | None = "12"
) -> list[str]:
    """Run `check_sbom_content` for the amd64 child.

    Args:
        rel: The loaded module.
        predicate: The predicate.
        name: The Dockerfile base name.
        tag: The Dockerfile base tag.

    Returns:
        The problems recorded.
    """
    problems: list[str] = []
    rel.check_sbom_content("linux/amd64", predicate, AMD, "example.test/m", name, tag, problems)
    return problems


def test_sbom_content_passes(rel: ModuleType) -> None:
    """A conforming SBOM records nothing, and an exact tag matches.

    Args:
        rel: The loaded script module.
    """
    assert sbom_problems(rel, sbom_predicate()) == []
    exact = sbom_predicate()
    exact["packages"][1]["externalRefs"][0]["referenceLocator"] = "pkg:deb/x?distro=debian-12"
    assert sbom_problems(rel, exact) == []


def test_sbom_content_missing_everything(rel: ModuleType) -> None:
    """No module, no distro and no describing package are all recorded.

    Args:
        rel: The loaded script module.
    """
    problems = sbom_problems(rel, {})
    assert len(problems) == 3
    assert "no package named" in problems[0]
    assert "no package carries a purl 'distro='" in problems[1]
    assert "no describing image package" in problems[2]


def test_sbom_content_distro_mismatches(rel: ModuleType) -> None:
    """Disagreeing, misnamed and misversioned distros are recorded.

    Args:
        rel: The loaded script module.
    """
    disagree = sbom_predicate()
    disagree["packages"].append(
        {"name": "z", "externalRefs": [{"referenceType": "purl", "referenceLocator": "pkg:x?distro=alpine-3"}]}
    )
    assert "disagree" in sbom_problems(rel, disagree)[0]
    assert "distro name 'debian' does not match" in sbom_problems(rel, sbom_predicate(), name="alpine")[0]
    assert "distro version '12.5' does not carry" in sbom_problems(rel, sbom_predicate(), tag="13")[0]


def test_sbom_content_describing_package_mismatches(rel: ModuleType) -> None:
    """A wrong digest and a wrong arch are recorded.

    Args:
        rel: The loaded script module.
    """
    predicate = sbom_predicate()
    predicate["packages"][2]["versionInfo"] = "sha256:other"
    predicate["packages"][2]["externalRefs"][0]["referenceLocator"] = "pkg:oci/x?arch=arm64"
    problems = sbom_problems(rel, predicate)
    assert "does not equal the child digest" in problems[0]
    assert "arch='arm64' does not equal" in problems[1]


def sbom_setup(
    rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, children: list[dict[str, str]]
) -> None:
    """Mock the repository files and children for `step_sbom`.

    Args:
        rel: The loaded module.
        monkeypatch: The fixture to patch with.
        tmp_path: The mock repository root.
        children: The index's children.
    """
    monkeypatch.setattr(rel, "ROOT", tmp_path)
    monkeypatch.setattr(rel, "SCHEMA_PATH", tmp_path / "schema.json")
    (tmp_path / "backend").mkdir()
    (tmp_path / "backend" / "go.mod").write_text("module example.test/m\n", encoding="utf-8")
    (tmp_path / "Dockerfile").write_text("FROM debian:12\n", encoding="utf-8")
    mock_children(rel, monkeypatch, children)


def sbom_router(
    attestation: tuple[int, str, str],
    schema: tuple[int, str, str] = OK,
    syft: tuple[int, str, str] = OK,
    regenerated: dict[str, Any] | None = None,
) -> ProcessRouter:
    """Build a cosign, pipx and syft mock; syft writes the regenerated file named by its output flag.

    Args:
        attestation: The `cosign verify-attestation` answer.
        schema: The schema validation answer.
        syft: The syft answer.
        regenerated: The SBOM syft writes.

    Returns:
        The router.
    """

    def answer(cmd: list[str]) -> tuple[int, str, str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.

        Returns:
            The answer the mock gives.
        """
        if cmd[0] == "cosign":
            return attestation
        if cmd[0] == "pipx":
            return schema
        if regenerated is not None:
            Path(cmd[-1].split("=", 1)[1]).write_text(json.dumps(regenerated), encoding="utf-8")
        return syft

    return ProcessRouter(answer)


def test_sbom_unreadable_and_empty(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """An unreadable index and an empty child list each stop the step.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    sbom_setup(rel, monkeypatch, tmp_path, [])
    problems: list[str] = []
    rel.step_sbom("r", DIGEST, problems)
    assert problems == ["sbom: no platform child to check"]
    mock_children(rel, monkeypatch, None)
    problems.clear()
    rel.step_sbom("r", DIGEST, problems)
    assert problems == ["unreadable"]


def test_sbom_passes(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """An attested SBOM that validates and regenerates identically records nothing.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    sbom_setup(rel, monkeypatch, tmp_path, [AMD])
    predicate = sbom_predicate()
    router = sbom_router((0, envelope(predicate) + "\n", ""), regenerated=predicate)
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_sbom("r", DIGEST, problems)
    assert problems == []
    assert (tmp_path / "predicate-amd64.spdx.json").is_file()


def test_sbom_attestation_failures(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Each way the attestation cannot be read is recorded, and the child is skipped.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    sbom_setup(rel, monkeypatch, tmp_path, [AMD])
    cases = [
        ((1, "", "denied"), "did not verify: denied"),
        ((0, envelope({}) + "\n" + envelope({}), ""), "printed 2"),
        ((0, '{"payload": "!!"}', ""), "could not extract the predicate"),
        ((0, envelope({"spdxVersion": "SPDX-2.2"}), ""), "extraction path wrong"),
    ]
    for attestation, expected in cases:
        router = sbom_router(attestation)
        monkeypatch.setattr(rel.subprocess, "run", router)
        problems: list[str] = []
        rel.step_sbom("r", DIGEST, problems)
        assert len(problems) == 1
        assert expected in problems[0]
        assert all(call[0] == "cosign" for call in router.calls)


def test_sbom_schema_and_regeneration_failures(
    rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A schema failure is recorded and a failed syft skips the comparison.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    sbom_setup(rel, monkeypatch, tmp_path, [AMD, ARM])
    predicate = sbom_predicate()
    router = sbom_router((0, envelope(predicate), ""), schema=(1, "so", "se"), syft=(1, "", ""))
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_sbom("r", DIGEST, problems)
    assert any("SPDX schema validation failed: sose" in problem for problem in problems)
    assert "sbom linux/amd64: regeneration with syft failed" in problems


def test_sbom_regeneration_mismatch(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Differing (name, version) pairs are recorded, and an unattested child is not regenerated.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    sbom_setup(rel, monkeypatch, tmp_path, [AMD, ARM])
    predicate = sbom_predicate()

    def answer(cmd: list[str]) -> tuple[int, str, str]:
        """Answer the call the test mocks.

        Args:
            cmd: The cmd.

        Returns:
            The answer the mock gives.
        """
        if cmd[0] == "cosign":
            return (0, envelope(predicate), "") if cmd[-1].endswith("sha256:a") else (1, "", "denied")
        if cmd[0] == "pipx":
            return OK
        Path(cmd[-1].split("=", 1)[1]).write_text(json.dumps({"packages": [{"name": "other"}]}), encoding="utf-8")
        return OK

    router = ProcessRouter(answer)
    monkeypatch.setattr(rel.subprocess, "run", router)
    problems: list[str] = []
    rel.step_sbom("r", DIGEST, problems)
    assert any("regeneration mismatch" in problem for problem in problems)
    assert sum(1 for call in router.calls if call[0] == "syft") == 1


# --- attached ---


def tree_router(index_out: str, child_out: str) -> ProcessRouter:
    """Build a `cosign tree` mock.

    Args:
        index_out: The output for the index digest.
        child_out: The output for any other digest.

    Returns:
        The router.
    """
    return ProcessRouter(lambda cmd: (0, index_out if cmd[-1].endswith(DIGEST) else child_out, ""))


GOOD_INDEX = "sigstore.dev/cosign/sign/v1 slsa.dev/provenance/v1"
GOOD_CHILD = "sigstore.dev/cosign/sign/v1 spdx.dev/Document"


def attached_dir(tmp_path: Path, names: tuple[str, ...] = ("compose.yaml", "config.example.json")) -> str:
    """Write a mock read-back directory.

    Args:
        tmp_path: The directory to build in.
        names: The asset file names.

    Returns:
        The directory path.
    """
    (tmp_path / "assets").mkdir()
    for name in names:
        (tmp_path / "assets" / name).write_text("", encoding="utf-8")
    (tmp_path / "notes.md").write_text(f"Image: r@{DIGEST}\n", encoding="utf-8")
    return str(tmp_path)


def test_attached_passes(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Complete trees, assets and notes record nothing.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    mock_children(rel, monkeypatch, [AMD])
    monkeypatch.setattr(rel.subprocess, "run", tree_router(GOOD_INDEX, GOOD_CHILD))
    problems: list[str] = []
    rel.step_attached("r", DIGEST, attached_dir(tmp_path), problems)
    assert problems == []


def test_attached_everything_missing(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Unreadable children, empty trees and absent files are each recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    mock_children(rel, monkeypatch, None)
    monkeypatch.setattr(rel.subprocess, "run", tree_router("", ""))
    problems: list[str] = []
    rel.step_attached("r", DIGEST, str(tmp_path), problems)
    assert problems[0] == "unreadable"
    assert problems[1] == "attached: no platform child to check"
    assert "did not show 'sigstore.dev/cosign/sign/v1'" in problems[2]
    assert "is not a directory" in problems[4]
    assert "notes.md does not exist" in problems[5]


def test_attached_child_tree_and_content_mismatch(
    rel: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A child tree missing a heading, wrong assets and wrong notes are recorded.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    mock_children(rel, monkeypatch, [AMD])
    monkeypatch.setattr(rel.subprocess, "run", tree_router(GOOD_INDEX, "sigstore.dev/cosign/sign/v1"))
    directory = attached_dir(tmp_path, names=("other.txt",))
    (tmp_path / "notes.md").write_text("nothing\n", encoding="utf-8")
    problems: list[str] = []
    rel.step_attached("r", DIGEST, directory, problems)
    assert len(problems) == 3
    assert "cosign tree linux/amd64 did not show 'spdx.dev/Document'" in problems[0]
    assert "release assets are ['other.txt']" in problems[1]
    assert "release notes do not contain" in problems[2]


# --- main ---


def run_main(rel: ModuleType, monkeypatch: pytest.MonkeyPatch, *argv: str) -> int:
    """Run `main` with the given arguments and the image environment set.

    Args:
        rel: The loaded module.
        monkeypatch: The fixture to patch with.
        *argv: The command-line arguments after the program name.

    Returns:
        The exit status.
    """
    monkeypatch.setattr(sys, "argv", ["verify_release.py", *argv])
    monkeypatch.setenv("REF", "r")
    monkeypatch.setenv("DIGEST", DIGEST)
    monkeypatch.setenv("COMMIT", COMMIT)
    monkeypatch.setenv("ARTIFACT_DIR", "dir")
    return rel.main()


@pytest.mark.parametrize("step", ["signature", "provenance", "sbom", "attached"])
def test_main_dispatches_each_step(
    rel: ModuleType, monkeypatch: pytest.MonkeyPatch, step: str, capsys: pytest.CaptureFixture[str]
) -> None:
    """Each step name reaches its function, and no problem prints ok.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        step: The step name under test.
        capsys: The output capture.
    """
    called: list[str] = []
    for name in ("step_signature", "step_provenance", "step_sbom", "step_attached"):
        monkeypatch.setattr(rel, name, lambda *_a, n=name: called.append(n))
    assert run_main(rel, monkeypatch, "--step", step) == 0
    assert called == [f"step_{step}"]
    assert capsys.readouterr().out == f"verify_release --step {step}: ok\n"


def test_main_reports_problems(
    rel: ModuleType, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """A recorded problem prints and returns 1.

    Args:
        rel: The loaded script module.
        monkeypatch: The fixture to patch with.
        capsys: The output capture.
    """
    monkeypatch.setattr(rel, "step_signature", lambda _r, _d, problems: problems.append("boom"))
    assert run_main(rel, monkeypatch, "--step", "signature") == 1
    assert "1 problem(s):\n  boom" in capsys.readouterr().err


def test_main_entry(monkeypatch: pytest.MonkeyPatch) -> None:
    """Run as a script, the exit status is `main`'s.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(sys, "argv", ["verify_release.py", "--step", "signature"])
    monkeypatch.setenv("REF", "r")
    monkeypatch.setenv("DIGEST", DIGEST)
    monkeypatch.setattr(subprocess, "run", ProcessRouter(lambda _cmd: (1, "", "no daemon")))
    with pytest.raises(SystemExit) as exit_info:
        run_script_as_main("verify_release")
    assert exit_info.value.code == 1
