"""Mocks of the process, network and entry-point calls the image harnesses make, shared by their tests."""

import contextlib
import email.message
import importlib.util
import io
import runpy
import subprocess
import sys
import urllib.error
from collections.abc import Callable
from pathlib import Path
from types import ModuleType
from unittest.mock import MagicMock, patch


def done(code: int = 0, out: bytes = b"", err: bytes = b"") -> subprocess.CompletedProcess[bytes]:
    """Build the result of a finished command.

    Args:
        code: The exit status.
        out: The bytes written to stdout.
        err: The bytes written to stderr.

    Returns:
        The completed process.
    """
    return subprocess.CompletedProcess([], code, out, err)


def response(status: int, body: bytes = b"") -> MagicMock:
    """Build an HTTP response usable as a context manager.

    Args:
        status: The status code.
        body: The response body.

    Returns:
        The mock response.
    """
    reply = MagicMock()
    reply.status = status
    reply.read.return_value = body
    reply.__enter__.return_value = reply
    return reply


def http_error(code: int, body: bytes = b"") -> urllib.error.HTTPError:
    """Build the error `urlopen` raises for a non-success status.

    Args:
        code: The status code.
        body: The response body.

    Returns:
        The error.
    """
    return urllib.error.HTTPError("http://host/path", code, "reason", email.message.Message(), io.BytesIO(body))


def capture[T](call: Callable[[], T]) -> tuple[T, str, str]:
    """Run a call and collect what it wrote to stdout and stderr.

    Args:
        call: The call to run.

    Returns:
        The call's result, its stdout and its stderr.
    """
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        result = call()
    return result, out.getvalue(), err.getvalue()


def run_as_main(script: Path, *arguments: str) -> tuple[object, str, str]:
    """Run a script as `__main__` and collect its exit status and output.

    Args:
        script: The script's path.
        *arguments: The command-line arguments after the script's name.

    Returns:
        The status the script exited with, its stdout and its stderr.
    """

    def call() -> object:
        """Run the script and return the status it exits with.

        Returns:
            The exit status.
        """
        with patch.object(sys, "argv", [str(script), *arguments]):
            try:
                runpy.run_path(str(script), run_name="__main__")
            except SystemExit as leaving:
                return leaving.code
        return None

    return capture(call)


def load(script: Path, name: str) -> ModuleType:
    """Load a script as a module under a name of its own, so same-named scripts of other directories do not collide.

    Args:
        script: The script's path.
        name: The module name to give it.

    Returns:
        The loaded module.

    Raises:
        ImportError: If the script cannot be loaded.
    """
    spec = importlib.util.spec_from_file_location(name, script)
    if spec is None or spec.loader is None:
        raise ImportError(f"{script} cannot be loaded")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module
