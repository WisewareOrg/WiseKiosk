"""Tests of the shared bring-up helpers, with docker, the network and the clock mocked."""

import itertools
from pathlib import Path
from unittest.mock import patch

import mock_bringup
import pytest
from mock_bringup import done, http_error, response

common = mock_bringup.load(Path(__file__).with_name("common.py"), "bringup_common")
HOUR = 1_000_000_000


def test_healthcheck_deadline_uses_the_declared_values() -> None:
    """Interval, retries and start period set the deadline."""
    declared = '{"Interval": 10000000000, "Retries": 2, "StartPeriod": 5000000000}'
    with patch("subprocess.run", return_value=done(out=declared)):
        assert common.healthcheck_deadline("img") == 5 + 10 * 3


def test_healthcheck_deadline_substitutes_dockers_defaults() -> None:
    """A null or empty declaration gets the defaults."""
    for declared in ("null", "{}"):
        with patch("subprocess.run", return_value=done(out=declared)):
            assert common.healthcheck_deadline("img") == 30 * 4


def test_healthcheck_deadline_reports_an_image_that_cannot_be_inspected() -> None:
    """A non-zero exit raises."""
    with (
        patch("subprocess.run", return_value=done(1, err="gone\n")),
        pytest.raises(common.HarnessError, match=r"image inspect img` exited 1 \(gone\)"),
    ):
        common.healthcheck_deadline("img")


def test_wait_healthy_returns_once_healthy() -> None:
    """A starting container is polled again until healthy."""
    with (
        patch("subprocess.run", side_effect=[done(out="starting\n"), done(out="healthy\n")]),
        patch("time.sleep") as sleep,
    ):
        common.wait_healthy("c", 10)
    sleep.assert_called_once()


def test_wait_healthy_reports_each_failure() -> None:
    """An uninspectable, an unhealthy and a never-healthy container each raise."""
    with (
        patch("subprocess.run", return_value=done(1, err="gone")),
        pytest.raises(common.HarnessError, match="exited 1"),
    ):
        common.wait_healthy("c", 10)
    with (
        patch("subprocess.run", return_value=done(out="unhealthy\n")),
        pytest.raises(common.HarnessError, match="reported unhealthy"),
    ):
        common.wait_healthy("c", 10)
    with (
        patch("subprocess.run", return_value=done(out="starting\n")),
        patch("time.sleep"),
        patch("time.monotonic", side_effect=itertools.count(0, 10.0)),
        pytest.raises(common.HarnessError, match="last status 'starting'"),
    ):
        common.wait_healthy("c", 25)


def test_assert_config_served_accepts_the_expected_bytes() -> None:
    """A 200 with the expected body passes."""
    with patch("urllib.request.urlopen", return_value=response(200, b"cfg")):
        common.assert_config_served("h:1", b"cfg")


def test_assert_config_served_reports_each_failure() -> None:
    """An HTTP error status and a differing body each raise."""
    with (
        patch("urllib.request.urlopen", side_effect=http_error(404)),
        pytest.raises(common.HarnessError, match="answered 404"),
    ):
        common.assert_config_served("h:1", b"cfg")
    with (
        patch("urllib.request.urlopen", return_value=response(200, b"other")),
        pytest.raises(common.HarnessError, match="5 byte"),
    ):
        common.assert_config_served("h:1", b"cfg")


def test_assert_running_image_accepts_a_matching_digest() -> None:
    """The container's image carrying the reference among its digests passes."""
    with patch("subprocess.run", side_effect=[done(out='"sha256:id"'), done(out='["img@d"]')]):
        common.assert_running_image("c", "img@d")


def test_assert_running_image_reports_each_failure() -> None:
    """A failing container inspection, a failing image inspection and a different image each raise."""
    with (
        patch("subprocess.run", return_value=done(1, err="gone")),
        pytest.raises(common.HarnessError, match="inspect c`"),
    ):
        common.assert_running_image("c", "img@d")
    with (
        patch("subprocess.run", side_effect=[done(out='"sha256:id"'), done(2, err="gone")]),
        pytest.raises(common.HarnessError, match="inspect sha256:id` exited 2"),
    ):
        common.assert_running_image("c", "img@d")
    with (
        patch("subprocess.run", side_effect=[done(out='"sha256:id"'), done(out="null")]),
        pytest.raises(common.HarnessError, match=r"resolves to \[\], not img@d"),
    ):
        common.assert_running_image("c", "img@d")


def test_imagetools_inspect_returns_the_field_or_the_detail() -> None:
    """A success yields the decoded field; a failure yields the stderr detail."""
    with patch("subprocess.run", return_value=done(out='{"a": 1}\n')) as run:
        assert common.imagetools_inspect("img@d", ".Manifest") == ({"a": 1}, None)
    assert "{{json .Manifest}}" in run.call_args.args[0]
    with patch("subprocess.run", return_value=done(1, err="bad\n")):
        assert common.imagetools_inspect("img@d", ".Manifest") == (None, "bad")
