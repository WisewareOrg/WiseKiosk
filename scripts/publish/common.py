#!/usr/bin/env python3
"""Helpers the publish-time SBOM/attestation producer and the verify job's checks all call.

docs/CI.md § Publishing and provenance: the platform children of a pushed release image are read
from the index rather than hardcoded, by `docker buildx imagetools inspect`, in
scripts/publish/sbom_attest.py, scripts/publish/verify_metadata.py and
scripts/publish/verify_release.py alike. Matches the shared-helper shape
scripts/bringup/common.py already takes for the same command against a different field.
"""

import json
import subprocess
from typing import Any


class CheckError(Exception):
    """A command this module ran did not produce what its caller needed."""


def imagetools_inspect(ref: str, digest: str, format: str | None = None, raw: bool = False) -> dict[str, Any]:
    """Run `docker buildx imagetools inspect` against ref@digest and parse its output as a JSON object.

    Exactly one of `format` (a Go template, e.g. '{{json .Manifest}}') or `raw` (the manifest's own
    JSON, unformatted) is given.

    Args:
        ref: The image reference, without a digest.
        digest: The digest to inspect, sha256:<hex>.
        format: The Go template passed as `--format`; required unless `raw` is set.
        raw: Whether to print the manifest's own JSON with `--raw` instead of a formatted view.

    Returns:
        The parsed JSON object the command printed.

    Raises:
        TypeError: Neither `format` nor `raw` was given.
        CheckError: The command exited non-zero or its output was not a JSON object.
    """
    args = ["docker", "buildx", "imagetools", "inspect", f"{ref}@{digest}"]
    if raw:
        args.append("--raw")
    elif format is None:
        raise TypeError("imagetools_inspect needs either format or raw")
    else:
        args.extend(["--format", format])
    result = subprocess.run(args, capture_output=True, text=True)
    if result.returncode != 0:
        raise CheckError(f"`{' '.join(args)}` exited {result.returncode}: {result.stderr.strip()}")
    try:
        parsed = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise CheckError(f"`{' '.join(args)}`: output did not parse as JSON: {error}") from error
    if not isinstance(parsed, dict):
        raise CheckError(f"`{' '.join(args)}`: output is a JSON {type(parsed).__name__}, expected an object")
    return parsed


def read_children(ref: str, digest: str) -> list[dict[str, str]]:
    """Read every platform child of the index at ref@digest.

    Args:
        ref: The image reference, without a digest.
        digest: The index digest, sha256:<hex>.

    Returns:
        One {"digest": ..., "platform": "os/arch"} mapping per child manifest.
    """
    manifest = imagetools_inspect(ref, digest, format="{{json .Manifest}}")
    return [
        {
            "digest": entry["digest"],
            "platform": f"{entry['platform']['os']}/{entry['platform']['architecture']}",
        }
        for entry in manifest.get("manifests", [])
    ]
