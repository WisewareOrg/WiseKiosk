"""Tests for scripts/publish/common.py."""

import json

import pytest

from script_mock import ProcessMock, load_script

CALL = ["docker", "buildx", "imagetools", "inspect", "r@sha256:d"]


class TestCommon:
    """The publish scripts' shared `docker buildx imagetools inspect` reads."""

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """Load the script and keep the patcher.

        Args:
            monkeypatch: The fixture to patch with.
        """
        self.common = load_script("scripts/publish/common.py")
        self.monkeypatch = monkeypatch

    def answer(self, *results: tuple[int, str, str]) -> ProcessMock:
        """Replace `subprocess.run` with a mock answering these results.

        Args:
            *results: The (returncode, stdout, stderr) of each expected call.

        Returns:
            The mock.
        """
        mock = ProcessMock(*results)
        self.monkeypatch.setattr(self.common.subprocess, "run", mock)
        return mock

    @pytest.mark.parametrize(
        ("options", "flags"),
        [({"format": "{{x}}"}, ["--format", "{{x}}"]), ({"raw": True}, ["--raw"])],
        ids=["format", "raw"],
    )
    def test_inspect_passes_its_flag_and_returns_the_parsed_json(
        self, options: dict[str, object], flags: list[str]
    ) -> None:
        """A call passes `--format` or `--raw` and returns what the command printed, parsed.

        Args:
            options: The keyword arguments of the call.
            flags: The flags that must follow the reference.
        """
        mock = self.answer((0, '{"a": 1}', ""))
        assert self.common.imagetools_inspect("r", "sha256:d", **options) == {"a": 1}
        assert mock.calls == [[*CALL, *flags]]

    def test_inspect_needs_format_or_raw(self) -> None:
        """Neither a format nor raw is a programming error."""
        with pytest.raises(TypeError):
            self.common.imagetools_inspect("r", "sha256:d")

    @pytest.mark.parametrize(
        ("result", "message"),
        [
            ((3, "", " boom \n"), "exited 3: boom"),
            ((0, "nope", ""), "did not parse as JSON"),
            ((0, "[1]", ""), "JSON list, expected an object"),
        ],
        ids=["non-zero-exit", "not-json", "not-an-object"],
    )
    def test_inspect_raises_check_error(self, result: tuple[int, str, str], message: str) -> None:
        """A non-zero exit carries the command's stderr; output that is not JSON, or not an object, says so.

        Args:
            result: What the mocked command answers.
            message: What the error must say.
        """
        self.answer(result)
        with pytest.raises(self.common.CheckError, match=message):
            self.common.imagetools_inspect("r", "sha256:d", raw=True)

    def test_read_children_gives_each_manifest_entry_a_digest_and_platform(self) -> None:
        """Each manifest entry becomes a digest and an os/arch platform; an index naming none yields none."""
        manifest = {
            "manifests": [
                {"digest": "sha256:a", "platform": {"os": "linux", "architecture": "amd64"}},
                {"digest": "sha256:b", "platform": {"os": "linux", "architecture": "arm64"}},
            ]
        }
        self.answer((0, json.dumps(manifest), ""), (0, "{}", ""))
        assert self.common.read_children("r", "sha256:d") == [
            {"digest": "sha256:a", "platform": "linux/amd64"},
            {"digest": "sha256:b", "platform": "linux/arm64"},
        ]
        assert self.common.read_children("r", "sha256:d") == []
