"""Tests for scripts/publish/common.py."""

import json

import pytest
from publish_mock import ProcessMock, load_script

common = load_script("common")


def test_imagetools_inspect_format(monkeypatch: pytest.MonkeyPatch) -> None:
    """A format call passes `--format` and returns the parsed object.

    Args:
        monkeypatch: The fixture to patch with.
    """
    mock = ProcessMock((0, '{"a": 1}', ""))
    monkeypatch.setattr(common.subprocess, "run", mock)
    assert common.imagetools_inspect("r", "sha256:d", format="{{x}}") == {"a": 1}
    assert mock.calls == [["docker", "buildx", "imagetools", "inspect", "r@sha256:d", "--format", "{{x}}"]]


def test_imagetools_inspect_raw(monkeypatch: pytest.MonkeyPatch) -> None:
    """A raw call passes `--raw`.

    Args:
        monkeypatch: The fixture to patch with.
    """
    mock = ProcessMock((0, "{}", ""))
    monkeypatch.setattr(common.subprocess, "run", mock)
    assert common.imagetools_inspect("r", "sha256:d", raw=True) == {}
    assert mock.calls[0][-1] == "--raw"


def test_imagetools_inspect_needs_format_or_raw() -> None:
    """Neither a format nor raw is a programming error."""
    with pytest.raises(TypeError):
        common.imagetools_inspect("r", "sha256:d")


def test_imagetools_inspect_nonzero(monkeypatch: pytest.MonkeyPatch) -> None:
    """A non-zero exit raises with the command's stderr.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(common.subprocess, "run", ProcessMock((3, "", " boom \n")))
    with pytest.raises(common.CheckError, match="exited 3: boom"):
        common.imagetools_inspect("r", "sha256:d", raw=True)


def test_imagetools_inspect_not_json(monkeypatch: pytest.MonkeyPatch) -> None:
    """Output that is not JSON raises.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(common.subprocess, "run", ProcessMock((0, "nope", "")))
    with pytest.raises(common.CheckError, match="did not parse as JSON"):
        common.imagetools_inspect("r", "sha256:d", raw=True)


def test_imagetools_inspect_not_an_object(monkeypatch: pytest.MonkeyPatch) -> None:
    """JSON that is not an object raises.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(common.subprocess, "run", ProcessMock((0, "[1]", "")))
    with pytest.raises(common.CheckError, match="JSON list, expected an object"):
        common.imagetools_inspect("r", "sha256:d", raw=True)


def test_read_children(monkeypatch: pytest.MonkeyPatch) -> None:
    """Each manifest entry becomes a digest and an os/arch platform.

    Args:
        monkeypatch: The fixture to patch with.
    """
    manifest = {
        "manifests": [
            {"digest": "sha256:a", "platform": {"os": "linux", "architecture": "amd64"}},
            {"digest": "sha256:b", "platform": {"os": "linux", "architecture": "arm64"}},
        ]
    }
    monkeypatch.setattr(common.subprocess, "run", ProcessMock((0, json.dumps(manifest), "")))
    assert common.read_children("r", "sha256:d") == [
        {"digest": "sha256:a", "platform": "linux/amd64"},
        {"digest": "sha256:b", "platform": "linux/arm64"},
    ]


def test_read_children_without_manifests(monkeypatch: pytest.MonkeyPatch) -> None:
    """A manifest naming no children yields none.

    Args:
        monkeypatch: The fixture to patch with.
    """
    monkeypatch.setattr(common.subprocess, "run", ProcessMock((0, "{}", "")))
    assert common.read_children("r", "sha256:d") == []
