"""Sphinx configuration for the WiseKiosk documentation site (ADR 0004 rev 3).

srcdir is docs/, confdir is docs/site/ (see docs/site/README.md).
"""

from __future__ import annotations

from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from sphinx.application import Sphinx

project = "WiseKiosk"

extensions = [
    "myst_parser",
    "sphinx_needs",
    "sphinxcontrib.mermaid",
]

source_suffix = {
    ".md": "markdown",
}

# Relative to srcdir (docs/) — the one toctree shim the canonical sources
# never carry.
root_doc = "site/index"

exclude_patterns = [
    "**/.venv",
    "architecture/node_modules",
    "architecture/model",
    "requirements/_published",
    "site/_build",
    "site/node_modules",
    "site/vendor",
]

# ```mermaid fences (ARCHITECTURE.md) are plain code blocks under MyST unless
# told to invoke sphinxcontrib-mermaid's directive instead.
myst_fence_as_directive = ["mermaid"]

# Generates ids for `#` and `##` headings — MyST generates none by default —
# so the canonical docs' "FILE.md#heading-slug" links resolve. Nothing links
# deeper than `##`.
myst_heading_anchors = 2

# --- sphinx-needs -----------------------------------------------------------
# One type per Doorstop document; prefix is blank because every need gets an
# explicit :id: from the transform (sphinx-needs only uses `prefix` when
# auto-generating an id).
needs_types = [
    {"directive": "sys", "title": "System need", "prefix": "", "color": "#BFD8D2", "style": "node"},
    {"directive": "srs", "title": "Software requirement", "prefix": "", "color": "#FEDCD2", "style": "node"},
    {"directive": "tst", "title": "Verification item", "prefix": "", "color": "#DCB239", "style": "node"},
]

# Matches Doorstop's PREFIX+digits ids explicitly rather than relying on
# sphinx-needs' default.
needs_id_regex = "^[A-Z]+[0-9]+$"

# A handful of canonical links point at a directory with no document to
# resolve to (Doorstop's sys/srs/tst dirs, the LikeC4 codegen output dir).
# Unfixable without editing those files; the underlying invariant is already
# covered by the more precise link gate (lychee, docs/CI.md § Documentation
# integrity), so this category is suppressed rather than a second, redundant
# source of truth.
suppress_warnings = ["myst.xref_missing"]

# furo has no "always expanded" nav option, but each section with children
# gets its own always-visible caret, independently clickable from the link
# text (no need to navigate into a section first). Search uses Sphinx's
# stock search.js/searchtools.js, so it always matches the installed Sphinx.
html_theme = "furo"

# Maps sphinx-needs' static light palette onto furo's mode-switching theme
# variables (see _static/needs-furo.css). vendor/ is swagger-ui-dist's copied
# assets and a copy of boundary/openapi.yaml (copy_explorer_assets.py,
# gitignored, regenerated every build) — the API explorer page's own static
# files, kept out of _static/ so nothing hand-authored sits beside them.
html_static_path = ["_static", "vendor"]
html_css_files = ["needs-furo.css"]

# root_doc lives in the silo, so the built landing page is site/index.html and
# the Pages root would otherwise 404; _root/ ships a stub that redirects / to
# site/.
html_extra_path = ["_root"]


def _nest_adrs_under_readme(app: Sphinx, docname: str, source: list[str]) -> None:
    """Append a hidden glob toctree to decisions/README at read time.

    Nests the ADR pages under it in the nav. In-memory only: the canonical file
    stays byte-identical; this is the toctree shim, kept in the silo.

    Args:
        app: The Sphinx application reading the document.
        docname: The document being read, relative to srcdir without suffix.
        source: One-element list holding the document text, mutated in place.
    """
    if docname == "decisions/README":
        source[0] += "\n\n```{toctree}\n:hidden:\n:glob:\n\n[0-9]*\nTEMPLATE\n```\n"


def setup(app: Sphinx) -> None:
    """Register the source-read hook that nests the ADR pages.

    Args:
        app: The Sphinx application being configured.
    """
    app.connect("source-read", _nest_adrs_under_readme)
