"""Tests of the native smoke harness, with the process, the socket, the network and the clock mocked."""

import io
import itertools
import struct
import subprocess
import sys
from collections.abc import Callable
from pathlib import Path
from unittest.mock import MagicMock, patch

import mock_native
import pytest
from mock_native import done, http_error, response

SCRIPT = Path(__file__).with_name("smoke.py")
smoke = mock_native.load(SCRIPT, "native_smoke")

BUILD_INFO = b"path\tx\nbuild\t-ldflags=-s\nbuild\tGOARM=6\nbuild\tGOARCH=arm\nbuild  x  y\n"


def elf(machine: int, width: int = 2, order: int = 1) -> bytes:
    """Build the first 20 bytes of an ELF header.

    Args:
        machine: The machine field.
        width: The ELF class byte.
        order: The data-encoding byte, 1 for little-endian.

    Returns:
        The header bytes.
    """
    ident = b"\x7fELF" + bytes([width, order]) + bytes(12)
    return ident + struct.pack("<H" if order == 1 else ">H", machine)


def test_fail_prints_each_problem() -> None:
    """The count and every problem go to stderr, and the status is 1."""
    status, _, err = mock_native.capture(lambda: smoke.fail(["a", "b"]))
    assert status == 1
    assert err == "2 problem(s):\n  a\n  b\n"


def test_machine_reads_the_declared_architecture(tmp_path: Path) -> None:
    """Width, byte order and machine are read from the header, an unknown machine in hex.

    Args:
        tmp_path: A temporary directory.
    """
    binary = tmp_path / "bin"
    for header, expected in (
        (elf(0x3E), ("elf64", "amd64")),
        (elf(0x28, width=1), ("elf32", "arm")),
        (elf(0xB7, order=2), ("elf64", "arm64")),
        (elf(0x99, width=3), ("class 3", "0x99")),
    ):
        binary.write_bytes(header)
        assert smoke.machine(str(binary)) == expected


def test_machine_reports_an_unreadable_short_or_non_elf_file(tmp_path: Path) -> None:
    """A missing file, a short file and a non-ELF file each raise.

    Args:
        tmp_path: A temporary directory.
    """
    binary = tmp_path / "bin"
    with pytest.raises(smoke.RunError, match="could not be read"):
        smoke.machine(str(binary))
    binary.write_bytes(b"\x7fELF")
    with pytest.raises(smoke.RunError, match="is not an ELF binary"):
        smoke.machine(str(binary))
    binary.write_bytes(b"X" * 20)
    with pytest.raises(smoke.RunError, match="is not an ELF binary"):
        smoke.machine(str(binary))


def test_build_setting_reads_the_recorded_value() -> None:
    """The value of the named build line is returned."""
    with patch("subprocess.run", return_value=done(out=BUILD_INFO)):
        assert smoke.build_setting("bin", "GOARM") == "6"


def test_build_setting_reports_each_failure() -> None:
    """A go that cannot run, a non-zero exit and an absent setting each raise."""
    with patch("subprocess.run", side_effect=OSError("no go")), pytest.raises(smoke.RunError, match="no go"):
        smoke.build_setting("bin", "GOARM")
    with (
        patch("subprocess.run", return_value=done(2, err=b"a\nwhy")),
        pytest.raises(smoke.RunError, match=r"exited 2 \(why\)"),
    ):
        smoke.build_setting("bin", "GOARM")
    with (
        patch("subprocess.run", return_value=done(out=BUILD_INFO)),
        pytest.raises(smoke.RunError, match="records no GOX"),
    ):
        smoke.build_setting("bin", "GOX")


def architecture(observed: str, expected: str, recorded: str = "6") -> list[str]:
    """Run `check_architecture` with a mocked recorded revision.

    Args:
        observed: The architecture the header declares.
        expected: What the caller asked for.
        recorded: The revision the binary records.

    Returns:
        The recorded problems.
    """
    problems: list[str] = []
    with patch.object(smoke, "build_setting", return_value=recorded):
        smoke.check_architecture("bin", observed, expected, problems)
    return problems


def test_check_architecture_accepts_a_match() -> None:
    """An architecture alone, or with its recorded revision, passes."""
    assert architecture("amd64", "amd64") == []
    assert architecture("arm", "arm/6") == []


def test_check_architecture_reports_each_mismatch() -> None:
    """A missing revision, an unwanted one, a wrong architecture and a wrong revision are each reported."""
    assert "names no GOARM" in architecture("arm", "arm")[0]
    assert "names a GOARM" in architecture("amd64", "amd64/6")[0]
    assert "is an arm64 build and this asked for amd64" in architecture("arm64", "amd64")[0]
    assert "records GOARM=7 and this asked for 6" in architecture("arm", "arm/6", recorded="7")[0]


def test_address_held_reports_a_listener() -> None:
    """A successful connection means the address is held."""
    with patch("socket.socket") as factory:
        probe = factory.return_value.__enter__.return_value
        probe.connect_ex.return_value = 0
        assert smoke.address_held()
        probe.connect_ex.return_value = 111
        assert not smoke.address_held()


def test_start_runs_the_binary_with_the_static_root() -> None:
    """The binary is started with the bundle as its static root."""
    output = MagicMock()
    with patch("subprocess.Popen") as popen:
        assert smoke.start("bin", "/root", output) is popen.return_value
    assert popen.call_args.args[0] == ["bin", "-static-root", "/root"]


def test_start_reports_a_binary_that_cannot_run() -> None:
    """An OSError becomes a RunError."""
    with patch("subprocess.Popen", side_effect=OSError("denied")), pytest.raises(smoke.RunError, match="denied"):
        smoke.start("bin", "/root", MagicMock())


def test_said_collapses_whitespace_or_notes_silence() -> None:
    """Output is one line; none is noted."""
    assert smoke.said(io.BytesIO(b"a  b\nc\n")) == "a b c"
    assert smoke.said(io.BytesIO(b"")) == "and said nothing"


def test_fetch_returns_a_status_and_reports_an_http_error_as_one() -> None:
    """A success and an HTTP error both yield their status."""
    with patch("urllib.request.urlopen", return_value=response(200)):
        assert smoke.fetch("/p") == 200
    with patch("urllib.request.urlopen", side_effect=http_error(404)):
        assert smoke.fetch("/p") == 404


def test_wait_ready_answers_after_retries() -> None:
    """An unreachable then a non-200 then a 200 answer is ready."""
    process = MagicMock()
    process.poll.return_value = None
    problems: list[str] = []
    with patch.object(smoke, "fetch", side_effect=[OSError(), 503, 200]), patch("time.sleep"):
        assert smoke.wait_ready(process, MagicMock(), problems)
    assert problems == []


def test_wait_ready_reports_an_early_exit_with_its_output() -> None:
    """A process that leaves before answering is reported with what it said."""
    process = MagicMock()
    process.poll.return_value = 3
    process.returncode = 3
    problems: list[str] = []
    with patch.object(smoke, "said", return_value="crash"):
        assert not smoke.wait_ready(process, MagicMock(), problems)
    assert "exited 3 before answering" in problems[0]
    assert "(crash)" in problems[0]


def test_wait_ready_gives_up_at_the_timeout() -> None:
    """A process that never answers is reported."""
    process = MagicMock()
    process.poll.return_value = None
    problems: list[str] = []
    with (
        patch.object(smoke, "fetch", side_effect=OSError()),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
    ):
        assert not smoke.wait_ready(process, MagicMock(), problems)
    assert "no 200" in problems[0]


def test_check_page_reports_each_failure() -> None:
    """A good page, an unreachable one and a non-200 one."""
    problems: list[str] = []
    with patch.object(smoke, "fetch", return_value=200):
        smoke.check_page("/root", problems)
    assert problems == []
    with patch.object(smoke, "fetch", side_effect=OSError("refused")):
        smoke.check_page("/root", problems)
    assert "could not be reached (refused)" in problems[0]
    with patch.object(smoke, "fetch", return_value=404):
        smoke.check_page("/root", problems)
    assert "answered 404, expected 200" in problems[1]


def test_stop_terminates_and_kills_a_process_that_stays() -> None:
    """A process that leaves when asked is only terminated; one that stays is killed."""
    process = MagicMock()
    smoke.stop(process)
    process.kill.assert_not_called()
    process.wait.side_effect = [subprocess.TimeoutExpired("bin", 5), None]
    smoke.stop(process)
    process.kill.assert_called_once()


def serving(ready: bool) -> tuple[list[str], MagicMock]:
    """Run `check_serving` over mocks.

    Args:
        ready: Whether the process answers.

    Returns:
        The recorded problems and the mock for `check_page`.
    """
    problems: list[str] = []
    with (
        patch.object(smoke, "start") as start,
        patch.object(smoke, "wait_ready", return_value=ready),
        patch.object(smoke, "check_page") as page,
        patch.object(smoke, "stop") as stop,
    ):
        smoke.check_serving("bin", "/root", problems)
    stop.assert_called_once_with(start.return_value)
    return problems, page


def test_check_serving_checks_the_page_once_the_process_answers() -> None:
    """A ready process has its page checked, and is always stopped."""
    _, page = serving(True)
    page.assert_called_once()


def test_check_serving_skips_the_page_when_nothing_answers() -> None:
    """No answer means no page check, and the process is still stopped."""
    _, page = serving(False)
    page.assert_not_called()


def test_main_prints_usage_for_the_wrong_argument_count() -> None:
    """Without exactly three arguments the usage line is printed and the status is 2."""
    with patch.object(sys, "argv", ["x", "bin"]):
        status, _, err = mock_native.capture(smoke.main)
    assert status == 2
    assert err.startswith("Usage: smoke.py <binary>")


def main_with(
    machine: tuple[str, str] | Exception = ("elf64", "amd64"),
    held: bool = False,
    serving: Callable[[str, str, list[str]], None] | None = None,
) -> tuple[object, str, str]:
    """Run `main` with three arguments and the named functions mocked.

    Args:
        machine: What `machine` returns, or the error it raises.
        held: Whether the address is held.
        serving: What `check_serving` does, if anything.

    Returns:
        The status, stdout and stderr.
    """
    with (
        patch.object(smoke, "machine", side_effect=[machine]),
        patch.object(smoke, "address_held", return_value=held),
        patch.object(smoke, "check_serving", side_effect=serving),
        patch.object(sys, "argv", ["x", "bin", "/root", "amd64"]),
    ):
        return mock_native.capture(smoke.main)


def test_main_passes_and_reports() -> None:
    """A matching, unheld, serving binary prints the success line."""
    status, out, _ = main_with()
    assert status == 0
    assert "bin (elf64, built for amd64) came up serving /root" in out


def test_main_fails_on_a_serving_problem() -> None:
    """A problem recorded while serving fails the run."""
    status, _, err = main_with(serving=lambda binary, root, problems: problems.append("bad"))
    assert status == 1
    assert "bad" in err


def test_main_fails_before_starting_on_an_architecture_mismatch() -> None:
    """A mismatch fails before the address is probed."""
    status, _, err = main_with(machine=("elf64", "arm64"))
    assert status == 1
    assert "asked for amd64" in err


def test_main_refuses_a_held_address() -> None:
    """Something already listening judged no binary."""
    status, _, err = main_with(held=True)
    assert status == 1
    assert "already listening on 127.0.0.1:8080" in err
    assert "this judged no binary" in err


def test_main_reports_an_unreadable_binary() -> None:
    """A RunError from reading the header judged no binary."""
    status, _, err = main_with(machine=smoke.RunError("unreadable"))
    assert status == 1
    assert "unreadable — this judged no binary" in err


def test_entry_point_exits_with_the_status_of_main() -> None:
    """Run as a script with a missing binary, the run fails."""
    status, _, err = mock_native.run_as_main(SCRIPT, "/nonexistent/bin", "/root", "amd64")
    assert status == 1
    assert "could not be read" in err
