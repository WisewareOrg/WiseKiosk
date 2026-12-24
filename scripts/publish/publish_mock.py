"""Mocks and loaders the publish scripts' tests share: module loading by path and a `subprocess` mock."""

import runpy
import subprocess
import sys
from collections.abc import Callable, Generator
from contextlib import contextmanager
from importlib.util import module_from_spec, spec_from_file_location
from pathlib import Path
from types import ModuleType
from typing import Any

PUBLISH_DIR = Path(__file__).resolve().parent


@contextmanager
def _sibling_imports() -> Generator[None]:
    """Make `common` resolve to the publish directory's module for the duration, then forget it.

    Yields:
        None: the caller imports or runs a publish script inside the block.
    """
    sys.path.insert(0, str(PUBLISH_DIR))
    sys.modules.pop("common", None)
    try:
        yield
    finally:
        sys.path.remove(str(PUBLISH_DIR))
        sys.modules.pop("common", None)


def load_script(name: str) -> ModuleType:
    """Import a publish script afresh, so module-level state starts empty.

    Args:
        name: The script's file stem.

    Returns:
        The module, named `publish_mock_<name>`.
    """
    spec = spec_from_file_location(f"publish_mock_{name}", PUBLISH_DIR / f"{name}.py")
    assert spec is not None
    assert spec.loader is not None
    module = module_from_spec(spec)
    with _sibling_imports():
        spec.loader.exec_module(module)
    return module


def run_script_as_main(name: str) -> dict[str, Any]:
    """Run a publish script with `__name__ == "__main__"`.

    Args:
        name: The script's file stem.

    Returns:
        The script's globals after it ran.
    """
    with _sibling_imports():
        return runpy.run_path(str(PUBLISH_DIR / f"{name}.py"), run_name="__main__")


class ProcessMock:
    """A replacement for `subprocess.run` that answers from a queue and records each call."""

    def __init__(self, *results: tuple[int, str, str]) -> None:
        """Queue the answers.

        Args:
            *results: One (returncode, stdout, stderr) per expected call, in order.
        """
        self.results = list(results)
        self.calls: list[list[str]] = []

    def __call__(self, cmd: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
        """Answer one call.

        Args:
            cmd: The command that would have run.
            **_kwargs: The keyword arguments that would have been passed, ignored.

        Returns:
            The next queued result as a completed process.
        """
        self.calls.append(cmd)
        returncode, stdout, stderr = self.results.pop(0)
        return subprocess.CompletedProcess(cmd, returncode, stdout, stderr)


class ProcessRouter:
    """A replacement for `subprocess.run` that answers by a function of the command."""

    def __init__(self, answer: Callable[[list[str]], tuple[int, str, str]]) -> None:
        """Store the answering function.

        Args:
            answer: Maps a command to its (returncode, stdout, stderr).
        """
        self.answer = answer
        self.calls: list[list[str]] = []

    def __call__(self, cmd: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
        """Answer one call.

        Args:
            cmd: The command that would have run.
            **_kwargs: The keyword arguments that would have been passed, ignored.

        Returns:
            The function's result as a completed process.
        """
        self.calls.append(cmd)
        returncode, stdout, stderr = self.answer(cmd)
        return subprocess.CompletedProcess(cmd, returncode, stdout, stderr)
