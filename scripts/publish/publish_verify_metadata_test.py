"""Tests for scripts/publish/verify_metadata.py."""

import subprocess
from collections.abc import Callable
from pathlib import Path
from types import ModuleType
from typing import Any

import pytest
from publish_mock import ProcessRouter, load_script, run_script_as_main

SCRIPT = "verify_metadata"
COMMIT = "c0ffee"
CHILD = {"digest": "sha256:a", "platform": "linux/amd64"}


@pytest.fixture
def meta() -> ModuleType:
    """Load the script with empty module state.

    Returns:
        The module.
    """
    return load_script(SCRIPT)


def nine(meta: ModuleType, **overrides: str) -> dict[str, str]:
    """Build a complete annotation or label set.

    Args:
        meta: The loaded module.
        **overrides: Values keyed by the key's last dotted segment.

    Returns:
        The nine keys, `.revision` the release commit unless overridden.
    """
    values = {key: "x" for key in meta.NINE_KEYS}
    values[meta.REVISION_KEY] = COMMIT
    for name, value in overrides.items():
        values[f"org.opencontainers.image.{name}"] = value
    return values


def write_workflow(root: Path, text: str) -> None:
    """Write the publish workflow under a mock root.

    Args:
        root: The mock repository root.
        text: The workflow's text.
    """
    path = root / ".github" / "workflows" / "publish.yml"
    path.parent.mkdir(parents=True)
    path.write_text(text, encoding="utf-8")


def test_declared_levels_absent_workflow(meta: ModuleType, tmp_path: Path) -> None:
    """A missing workflow records a problem.

    Args:
        meta: The loaded script module.
        tmp_path: The temporary directory.
    """
    meta.__dict__["ROOT"] = tmp_path
    assert meta.declared_levels() == []
    assert "is absent" in meta.problems[0]


def test_declared_levels_no_declaration(meta: ModuleType, tmp_path: Path) -> None:
    """A workflow without the declaration records a problem.

    Args:
        meta: The loaded script module.
        tmp_path: The temporary directory.
    """
    meta.__dict__["ROOT"] = tmp_path
    write_workflow(tmp_path, "name: x\n")
    assert meta.declared_levels() == []
    assert "no DOCKER_METADATA_ANNOTATIONS_LEVELS" in meta.problems[0]


def test_declared_levels_empty(meta: ModuleType, tmp_path: Path) -> None:
    """A declaration of only separators declares no level.

    Args:
        meta: The loaded script module.
        tmp_path: The temporary directory.
    """
    meta.__dict__["ROOT"] = tmp_path
    write_workflow(tmp_path, "  DOCKER_METADATA_ANNOTATIONS_LEVELS: ,\n")
    assert meta.declared_levels() == []
    assert "declares no level" in meta.problems[0]


def test_declared_levels(meta: ModuleType, tmp_path: Path) -> None:
    """Declared levels are split and stripped.

    Args:
        meta: The loaded script module.
        tmp_path: The temporary directory.
    """
    meta.__dict__["ROOT"] = tmp_path
    write_workflow(tmp_path, "  DOCKER_METADATA_ANNOTATIONS_LEVELS: index,manifest\n")
    assert meta.declared_levels() == ["index", "manifest"]
    assert meta.problems == []


def test_check_surface(meta: ModuleType) -> None:
    """A surface passes, or records why not.

    Args:
        meta: The loaded script module.
    """
    meta.check_surface("s", None, COMMIT)
    meta.check_surface("s", {}, COMMIT)
    meta.check_surface("s", {meta.REVISION_KEY: COMMIT}, COMMIT)
    meta.check_surface("s", nine(meta, revision="other"), COMMIT)
    assert len(meta.problems) == 4
    assert "carries no annotations" in meta.problems[0]
    assert "missing or empty" in meta.problems[2]
    assert "expected the release commit" in meta.problems[3]
    assert meta.surfaces_checked == 0
    meta.check_surface("s", nine(meta), COMMIT)
    assert meta.surfaces_checked == 1


def mock_inspect(
    meta: ModuleType, monkeypatch: pytest.MonkeyPatch, answer: Callable[..., dict[str, Any]]
) -> list[tuple[str, str]]:
    """Replace `imagetools_inspect`.

    Args:
        meta: The loaded module.
        monkeypatch: The fixture to patch with.
        answer: Called with (digest, format, raw) and returning the object, or raising.

    Returns:
        The (digest, format) pairs asked, in order.
    """
    asked: list[tuple[str, str]] = []

    def inspect(_ref: str, digest: str, format: str | None = None, raw: bool = False) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            digest: The digest.
            format: The format.
            raw: The raw.

        Returns:
            The answer the mock gives.
        """
        asked.append((digest, format or "raw"))
        return answer(digest, format, raw)

    monkeypatch.setattr(meta, "imagetools_inspect", inspect)
    return asked


def test_check_labels_unreadable(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """An inspect failure records a problem.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """

    def answer(*_args: object) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            *_args: The args.

        Returns:
            The answer the mock gives.
        """
        raise meta.CheckError("bad")

    mock_inspect(meta, monkeypatch, answer)
    assert meta.check_labels("r", "d", [CHILD], COMMIT) == 0
    assert meta.problems == ["labels: bad"]


def test_check_labels_single_config_mismatch(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A bare config with several children records a problem.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_inspect(meta, monkeypatch, lambda *_a: {"config": {}})
    children = [CHILD, {"digest": "sha256:b", "platform": "linux/arm64"}]
    assert meta.check_labels("r", "d", children, COMMIT) == 0
    assert "single config but the index has 2" in meta.problems[0]


def test_check_labels_single_config(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """A bare config with one child is that child's.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_inspect(meta, monkeypatch, lambda *_a: {"config": {"Labels": nine(meta)}})
    assert meta.check_labels("r", "d", [CHILD], COMMIT) == 1
    assert meta.problems == []


def test_check_labels_keyed_by_platform(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Each child's entry is checked, failures recorded, and none passing is a problem.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    children = [
        CHILD,
        {"digest": "sha256:b", "platform": "linux/arm64"},
        {"digest": "sha256:c", "platform": "linux/riscv64"},
        {"digest": "sha256:d", "platform": "linux/s390x"},
    ]
    image = {
        "linux/amd64": {"config": {"Labels": nine(meta)}},
        "linux/arm64": {"config": {}},
        "linux/riscv64": {"config": {"Labels": nine(meta, revision="other")}},
    }
    mock_inspect(meta, monkeypatch, lambda *_a: image)
    assert meta.check_labels("r", "d", children, COMMIT) == 1
    assert len(meta.problems) == 3
    assert "labels linux/arm64" in meta.problems[0]
    assert "'.revision' is 'other'" in meta.problems[1]
    assert "linux/s390x (sha256:d): no config found" in meta.problems[2]


def test_check_labels_none_checked(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """No checked child config is itself a problem.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    mock_inspect(meta, monkeypatch, lambda *_a: {})
    assert meta.check_labels("r", "d", [CHILD], COMMIT) == 0
    assert meta.problems[-1] == "labels: no child config was checked"


def test_index_raw_caches(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """The index's manifest is fetched once, a failure included.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    asked = mock_inspect(meta, monkeypatch, lambda *_a: {"k": 1})
    cache: dict[str, Any] = {}
    assert meta.index_raw("r", "d", cache) == {"k": 1}
    assert meta.index_raw("r", "d", cache) == {"k": 1}
    assert len(asked) == 1

    def answer(*_args: object) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            *_args: The args.

        Returns:
            The answer the mock gives.
        """
        raise meta.CheckError("bad")

    mock_inspect(meta, monkeypatch, answer)
    assert meta.index_raw("r", "other", cache) is None
    assert meta.index_raw("r", "other", cache) is None
    assert meta.problems == ["bad"]


def test_check_manifest_level(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Each child's own manifest is checked, an unreadable one recorded.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """

    def answer(digest: str, *_args: object) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            digest: The digest.
            *_args: The args.

        Returns:
            The answer the mock gives.
        """
        if digest == "sha256:a":
            return {"annotations": nine(meta)}
        raise meta.CheckError("bad")

    mock_inspect(meta, monkeypatch, answer)
    meta.check_manifest_level("r", [CHILD, {"digest": "sha256:b", "platform": "linux/arm64"}], COMMIT)
    assert meta.surfaces_checked == 1
    assert meta.problems == ["bad"]


def test_check_descriptor_level(meta: ModuleType) -> None:
    """Each child's descriptor is checked, an absent one recorded.

    Args:
        meta: The loaded script module.
    """
    raw = {"manifests": [{"digest": "sha256:a", "annotations": nine(meta)}]}
    meta.check_descriptor_level(raw, [CHILD, {"digest": "sha256:b", "platform": "linux/arm64"}], COMMIT)
    assert meta.surfaces_checked == 1
    assert "sha256:b: not found among the index's manifests" in meta.problems[0]


def test_check_descriptor_level_without_manifests(meta: ModuleType) -> None:
    """A raw manifest listing none records the child as absent.

    Args:
        meta: The loaded script module.
    """
    meta.check_descriptor_level({}, [CHILD], COMMIT)
    assert len(meta.problems) == 1


def test_check_levels(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """Every level routes to its own surface and an unknown level is a problem.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """
    raw = {"annotations": nine(meta), "manifests": [{"digest": "sha256:a", "annotations": nine(meta)}]}
    asked = mock_inspect(meta, monkeypatch, lambda *_a: raw)
    meta.check_levels("r", "d", [CHILD], ["index", "manifest", "manifest-descriptor", "bogus"], COMMIT)
    assert meta.surfaces_checked == 3
    assert asked == [("d", "raw"), ("sha256:a", "raw")]
    assert meta.problems == [f"{meta.WORKFLOW}: unrecognised annotation level 'bogus'"]


def test_check_levels_unreadable_index(meta: ModuleType, monkeypatch: pytest.MonkeyPatch) -> None:
    """An unreadable index skips the index-derived levels.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
    """

    def answer(*_args: object) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            *_args: The args.

        Returns:
            The answer the mock gives.
        """
        raise meta.CheckError("bad")

    mock_inspect(meta, monkeypatch, answer)
    meta.check_levels("r", "d", [CHILD], ["index", "manifest-descriptor"], COMMIT)
    assert meta.surfaces_checked == 0
    assert meta.problems == ["bad"]


def run_main(
    meta: ModuleType,
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
    levels: str,
    answer: Callable[..., dict[str, Any]],
) -> int:
    """Run `main` against a mock workflow and mock inspection.

    Args:
        meta: The loaded module.
        monkeypatch: The fixture to patch with.
        tmp_path: The mock repository root.
        levels: The declared levels' text.
        answer: The inspect answer function.

    Returns:
        `main`'s exit status.
    """
    monkeypatch.setenv("REF", "r")
    monkeypatch.setenv("DIGEST", "d")
    monkeypatch.setenv("COMMIT", COMMIT)
    meta.__dict__["ROOT"] = tmp_path
    write_workflow(tmp_path, f"DOCKER_METADATA_ANNOTATIONS_LEVELS: {levels}\n")
    manifest = {"manifests": [{"digest": "sha256:a", "platform": {"os": "linux", "architecture": "amd64"}}]}

    def inspect(ref: str, digest: str, format: str | None = None, raw: bool = False) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            ref: The ref.
            digest: The digest.
            format: The format.
            raw: The raw.

        Returns:
            The answer the mock gives.
        """
        if format == "{{json .Manifest}}":
            return manifest
        return answer(ref, digest, format, raw)

    monkeypatch.setattr(meta, "imagetools_inspect", inspect)
    monkeypatch.setattr(meta, "read_children", lambda ref, digest: meta_children(meta, inspect, ref, digest))
    return meta.main()


def meta_children(
    meta: ModuleType, inspect: Callable[..., dict[str, Any]], ref: str, digest: str
) -> list[dict[str, str]]:
    """Read the children through the mock inspection.

    Args:
        meta: The loaded module.
        inspect: The mock `imagetools_inspect`.
        ref: The image reference.
        digest: The index digest.

    Returns:
        The children.
    """
    inspected = inspect(ref, digest, format="{{json .Manifest}}")
    return [
        {"digest": e["digest"], "platform": f"{e['platform']['os']}/{e['platform']['architecture']}"}
        for e in inspected["manifests"]
    ]


def test_main_passes(
    meta: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A conforming image passes.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """

    def answer(_ref: str, _digest: str, format: str | None, _raw: bool) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            _digest: The digest.
            format: The format.
            _raw: The raw.

        Returns:
            The answer the mock gives.
        """
        if format:
            return {"config": {"Labels": nine(meta)}}
        return {"annotations": nine(meta)}

    assert run_main(meta, monkeypatch, tmp_path, "index", answer) == 0
    assert "1 annotation level(s), 1 surface(s), 1 child config(s)" in capsys.readouterr().out


def test_main_reports_problems(
    meta: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """A failing surface returns 1 with every problem listed.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
        capsys: The output capture.
    """

    def answer(_ref: str, _digest: str, format: str | None, _raw: bool) -> dict[str, Any]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            _digest: The digest.
            format: The format.
            _raw: The raw.

        Returns:
            The answer the mock gives.
        """
        if format:
            return {"config": {"Labels": nine(meta)}}
        return {}

    assert run_main(meta, monkeypatch, tmp_path, "index", answer) == 1
    err = capsys.readouterr().err
    assert "verify_metadata: 2 problem(s)" in err
    assert "no annotation surface was successfully checked" in err


def test_main_no_children(meta: ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """An unreadable index records the failure and the absence of children.

    Args:
        meta: The loaded script module.
        monkeypatch: The fixture to patch with.
        tmp_path: The temporary directory.
    """
    monkeypatch.setenv("REF", "r")
    monkeypatch.setenv("DIGEST", "d")
    monkeypatch.setenv("COMMIT", COMMIT)
    meta.__dict__["ROOT"] = tmp_path

    def read(_ref: str, _digest: str) -> list[dict[str, str]]:
        """Answer the call the test mocks.

        Args:
            _ref: The ref.
            _digest: The digest.

        Returns:
            The answer the mock gives.
        """
        raise meta.CheckError("unreadable")

    monkeypatch.setattr(meta, "read_children", read)
    assert meta.main() == 1
    assert meta.problems[:2] == ["unreadable", "the pushed index r@d names no platform child"]


def test_main_entry(monkeypatch: pytest.MonkeyPatch) -> None:
    """Run as a script, the exit status is `main`'s.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setenv("REF", "r")
    monkeypatch.setenv("DIGEST", "d")
    monkeypatch.setenv("COMMIT", COMMIT)
    monkeypatch.setattr(subprocess, "run", ProcessRouter(lambda _cmd: (1, "", "no daemon")))
    with pytest.raises(SystemExit) as exit_info:
        run_script_as_main(SCRIPT)
    assert exit_info.value.code == 1
