"""What the script tests share: a script loaded by path, and a mock of `subprocess.run`."""

import subprocess
import sys
from importlib.util import module_from_spec, spec_from_file_location
from pathlib import Path
from types import ModuleType

ROOT = Path(__file__).resolve().parent


def load_script(path: str, name: str | None = None, located_at: Path | None = None) -> ModuleType:
    """Execute a script afresh, so module-level state starts empty and a sibling `common` is its own directory's.

    Args:
        path: The script's path from the repository root.
        name: The module's `__name__`; `"__main__"` runs the script as the command line does. Defaults to its stem.
        located_at: Where the script reads its own `__file__` to be, for one that finds its tree from there. The code
            is still the script's own file, so coverage counts it.

    Returns:
        The module, after it ran.
    """
    script = ROOT / path
    spec = spec_from_file_location(name or script.stem.replace("-", "_"), script)
    assert spec is not None
    assert spec.loader is not None
    module = module_from_spec(spec)
    if located_at is not None:
        module.__file__ = str(located_at)
    sys.path.insert(0, str(script.parent))
    sys.modules.pop("common", None)
    try:
        spec.loader.exec_module(module)
    finally:
        sys.path.remove(str(script.parent))
        sys.modules.pop("common", None)
    return module


class ProcessMock:
    """A replacement for `subprocess.run` that answers from a queue and records each call."""

    def __init__(self, *results: tuple[int, str, str]) -> None:
        """Queue the answers.

        Args:
            *results: One (returncode, stdout, stderr) per expected call, in order.
        """
        self.results = list(results)
        self.calls: list[list[str]] = []
        self.kwargs: list[dict[str, object]] = []

    def __call__(self, cmd: list[str], **kwargs: object) -> subprocess.CompletedProcess[str]:
        """Answer one call.

        Args:
            cmd: The command that would have run.
            **kwargs: The keyword arguments the caller passed.

        Returns:
            The next queued result as a completed process.
        """
        self.calls.append(cmd)
        self.kwargs.append(kwargs)
        returncode, stdout, stderr = self.results.pop(0)
        return subprocess.CompletedProcess(cmd, returncode, stdout, stderr)
