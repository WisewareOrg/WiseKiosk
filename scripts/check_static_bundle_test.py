"""Tests for `check-static-bundle.py`, run over temporary build trees."""

import importlib.util
import json
import runpy
from pathlib import Path
from types import ModuleType

import pytest

SCRIPT = Path(__file__).resolve().parent / "check-static-bundle.py"
CLEAN_HTML = '<html><head><title>t</title></head><body><div id="app"></div><script src="a.js"></script></body></html>'


def load() -> ModuleType:
    """Import the hyphen-named script by path.

    Returns:
        The module.
    """
    spec = importlib.util.spec_from_file_location("check_static_bundle", SCRIPT)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def point(module: ModuleType, root: Path) -> None:
    """Root the module's paths at a temporary tree.

    Args:
        module: The module.
        root: The tree root.
    """
    vars(module)["ROOT"] = root
    vars(module)["FRONTEND"] = root / "frontend"
    vars(module)["DIST"] = module.FRONTEND / "dist"
    vars(module)["MODULE_GRAPH"] = module.FRONTEND / ".vite" / "module-graph.json"
    vars(module)["ALLOWLIST"] = module.FRONTEND / "bundle-allowlist.json"


def write(path: Path, text: str) -> None:
    """Write a file, creating its directory.

    Args:
        path: The file.
        text: The content.
    """
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


@pytest.fixture
def tree(tmp_path: Path) -> tuple[ModuleType, Path]:
    """A conforming build tree with the module rooted at it.

    Args:
        tmp_path: The test's temporary directory.

    Returns:
        The module and the frontend directory.
    """
    module = load()
    point(module, tmp_path)
    front = tmp_path / "frontend"
    write(front / "dist" / "index.html", CLEAN_HTML)
    write(front / "dist" / "assets" / "a.js", "")
    write(front / "vite.config.ts", "import { x } from './plugin';\nexport default {};\n")
    write(front / "plugin.ts", "import cfg from './vite.config.ts';\n")
    write(
        front / ".vite" / "module-graph.json",
        json.dumps(["/p/node_modules/svelte/a.js", "/p/node_modules/@s/k/b.js", "src/App.svelte"]),
    )
    write(front / "bundle-allowlist.json", json.dumps(["svelte", "@s/k"]))
    return module, front


def body_findings(html: str) -> list[str]:
    """Run the HTML parser over a document.

    Args:
        html: The document.

    Returns:
        What the parser recorded as rendered content.
    """
    parser = load().Body()
    parser.feed(html)
    return parser.rendered


def test_body_accepts_an_empty_mount() -> None:
    """Contentless tags and an empty mount record nothing."""
    assert body_findings(CLEAN_HTML) == []


def test_body_records_nesting_and_text() -> None:
    """Nesting under a content tag and text inside one are recorded."""
    found = body_findings('<html><body><div id="app"><p>hi</p>stray<span><b></div></span></body></html>')
    assert "<p> nested inside <div>" in found
    assert "text inside <p>: 'hi'" in found
    assert "text inside <div>: 'stray'" in found
    assert "<b> nested inside <span>" in found


def test_body_ignores_text_outside_content_elements() -> None:
    """Text straight in the body and whitespace inside an element record nothing."""
    assert body_findings("<html><body>loose<div>  </div></body></html>") == []


def test_fail_reports_sorted_input(tree: tuple[ModuleType, Path], capsys: pytest.CaptureFixture[str]) -> None:
    """The count and each problem go to stderr; status 1.

    Args:
        tree: The module and its frontend directory.
        capsys: The captured output.
    """
    module, _ = tree
    assert module.fail(["x"]) == 1
    assert capsys.readouterr().err == "1 problem(s):\n  x\n"


def test_check_entry_cases(tree: tuple[ModuleType, Path]) -> None:
    """A clean entry passes; none, two and rendered content are each reported.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    problems: list[str] = []
    module.check_entry(problems)
    assert problems == []
    write(front / "dist" / "second.html", CLEAN_HTML)
    module.check_entry(problems)
    assert "expected exactly one HTML entry in frontend/dist/, found 2: index.html, second.html" in problems[0]
    (front / "dist" / "second.html").unlink()
    (front / "dist" / "index.html").unlink()
    module.check_entry(problems)
    assert "found 0: none" in problems[1]
    write(front / "dist" / "index.html", "<body><div><p>x</p></div></body>")
    module.check_entry(problems)
    assert "index.html: body carries rendered content — <p> nested inside <div>" in problems[2]


def test_check_no_server_half(tree: tuple[ModuleType, Path]) -> None:
    """A server directory and a server-named chunk are reported; ordinary files are not.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    problems: list[str] = []
    module.check_no_server_half(problems)
    assert problems == []
    write(front / "dist" / "server" / "x.js", "")
    write(front / "dist" / "assets" / "entry-server.js", "")
    module.check_no_server_half(problems)
    assert problems == [
        "frontend/dist/assets/entry-server.js is named as a server entry",
        "frontend/dist/server/ is a server half of the build",
    ]


def test_build_configuration_walks_imports(tree: tuple[ModuleType, Path]) -> None:
    """Imports are followed transitively, once each, through a file, an index and a cycle.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    write(
        front / "plugin.ts", "import cfg from './vite.config.ts';\nimport('./lib');\nexport * from './lib/other.ts';\n"
    )
    write(front / "lib" / "index.ts", "")
    write(front / "lib" / "other.ts", "")
    problems: list[str] = []
    population = module.build_configuration(problems)
    assert problems == []
    assert [path.relative_to(front).as_posix() for path, _ in population] == [
        "lib/index.ts",
        "lib/other.ts",
        "plugin.ts",
        "vite.config.ts",
    ]


def test_build_configuration_reports_unresolved_and_absent(tree: tuple[ModuleType, Path]) -> None:
    """An import that resolves to no file and an absent entry are problems.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    write(front / "plugin.ts", "import x from './missing';\n")
    problems: list[str] = []
    module.build_configuration(problems)
    assert problems == [
        "frontend/plugin.ts imports './missing', which resolves to no file — this cannot judge a module it cannot open"
    ]
    (front / "vite.config.ts").unlink()
    problems.clear()
    assert module.build_configuration(problems) == []
    assert problems == ["frontend/vite.config.ts is absent — this judged no build configuration"]


def test_check_configuration(tree: tuple[ModuleType, Path]) -> None:
    """A clean configuration passes; an SSR declaration and an absent entry are reported.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    problems: list[str] = []
    module.check_configuration(problems)
    assert problems == []
    write(front / "plugin.ts", "const adapter = 1;\n")
    module.check_configuration(problems)
    assert problems == ["frontend/plugin.ts:1 declares 'adapter'"]
    (front / "vite.config.ts").unlink()
    problems.clear()
    module.check_configuration(problems)
    assert problems[-1] == "no build configuration file was read — this judged no declaration"


def test_check_module_graph(tree: tuple[ModuleType, Path]) -> None:
    """A matching graph returns its packages; each deviation is reported.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    problems: list[str] = []
    assert module.check_module_graph(problems) == {"svelte", "@s/k"}
    assert problems == []
    write(
        front / ".vite" / "module-graph.json",
        json.dumps(["/p/node_modules/svelte/a.js", "/p/node_modules/rogue/c.js", "src/x.mock.svelte"]),
    )
    assert module.check_module_graph(problems) == {"svelte", "rogue"}
    assert "src/x.mock.svelte is a test mock in the emitted module graph — a mock is never shipped" in problems
    assert any(problem.startswith("rogue is in the emitted module graph") for problem in problems)
    assert any(problem.startswith("@s/k is allowlisted but reaches no emitted module") for problem in problems)


def test_check_module_graph_absent_and_empty(tree: tuple[ModuleType, Path]) -> None:
    """An absent graph and an empty one each judge nothing.

    Args:
        tree: The module and its frontend directory.
    """
    module, front = tree
    problems: list[str] = []
    write(front / ".vite" / "module-graph.json", "[]")
    assert module.check_module_graph(problems) == set()
    assert problems == ["the emitted module graph names no module — this judged nothing"]
    (front / ".vite" / "module-graph.json").unlink()
    problems.clear()
    assert module.check_module_graph(problems) == set()
    assert "is absent — run `just check-build` first" in problems[0]


def test_main_passes_on_a_conforming_tree(tree: tuple[ModuleType, Path], capsys: pytest.CaptureFixture[str]) -> None:
    """A conforming tree prints its summary and returns 0.

    Args:
        tree: The module and its frontend directory.
        capsys: The captured output.
    """
    module, _ = tree
    assert module.main() == 0
    assert "and 2 npm package(s) in the emitted graph, every one allowlisted: @s/k, svelte" in capsys.readouterr().out


def test_main_fails_without_dist_or_scripts(tree: tuple[ModuleType, Path], capsys: pytest.CaptureFixture[str]) -> None:
    """An absent dist fails at once; a dist with no script is a problem among the rest.

    Args:
        tree: The module and its frontend directory.
        capsys: The captured output.
    """
    module, front = tree
    (front / "dist" / "assets" / "a.js").unlink()
    assert module.main() == 1
    assert "an emitted tree with nothing in it is not a bundle" in capsys.readouterr().err
    for path in sorted((front / "dist").rglob("*"), reverse=True):
        path.unlink() if path.is_file() else path.rmdir()
    (front / "dist").rmdir()
    assert module.main() == 1
    assert "frontend/dist/ is absent" in capsys.readouterr().err


def test_entry_point_exits_with_main_status(monkeypatch: pytest.MonkeyPatch) -> None:
    """Running as `__main__` exits with `main`'s status; a dist mocked as absent gives 1.

    Args:
        monkeypatch: The pytest monkeypatch.
    """
    monkeypatch.setattr(Path, "is_dir", lambda _self: False)
    with pytest.raises(SystemExit) as raised:
        runpy.run_path(str(SCRIPT), run_name="__main__")
    assert raised.value.code == 1
