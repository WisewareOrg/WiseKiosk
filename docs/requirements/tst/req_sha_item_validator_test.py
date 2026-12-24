"""Tests for the Doorstop item-validator hook `.req_sha_item_validator.py`."""

import importlib.util
from pathlib import Path

from wise_ci.reqs.req_sha_item_validator import item_validator

SCRIPT = Path(__file__).resolve().parent / ".req_sha_item_validator.py"


def test_the_hook_exports_the_shipped_validator() -> None:
    """The hook module re-exports `item_validator` and nothing else."""
    spec = importlib.util.spec_from_file_location("req_sha_item_validator_hook", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    assert module.item_validator is item_validator
    assert module.__all__ == ["item_validator"]
