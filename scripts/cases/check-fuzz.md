# `check-fuzz`

The inputs this check has been run against, in both directions. What it *asserts* is
[`docs/CI.md`](../../docs/CI.md) § *Backend fuzz*'s, and what the targets it runs guarantee is
[`docs/TESTING.md`](../../docs/TESTING.md)'s Fuzz row; how to run a case is
[`../README.md`](../README.md)'s.

Every case is a `git archive` of the commit landing `scripts/check-fuzz.py`, `97999d05`
(`scripts/check-fuzz.py`, md5 `5b8e931625be87a6ebf923ff9bdac1f3`; `justfile`, md5
`f6c7562962a0264b398b266722fd9930`), with the seed applied, then `just check-fuzz` run inside the copy;
each seed's landing shows in the run itself (the failure it causes, or the count) or in a `grep` of the
copy. A `go` that cannot be executed is not handled: the `FileNotFoundError` propagates and the run exits
non-zero without printing a count, so no row is recorded for it.

**Why a hang case proves two mechanisms, not one.** Go's fuzzing engine reports a panic the moment
it happens, which the rows below confirm. For a hang, its own documentation describes a
per-execution timeout ("the fuzz target took too long to complete... this may fail due to a deadlock
or infinite loop", <https://go.dev/security/fuzz/>) — but that detection did not resolve inside this
tier's ten-second search budget in any run below: a hang reachable from the tracked seed corpus ran
the full budget and exited `PASS`, the hung entry silently dropped. `runWithin`'s one-second
per-input deadline is what actually catches a hang at this budget, and the rows below are what
proves it does.

| Direction | Case | Input |
|---|---|---|
| Must fail | A new fuzz target in a module, no roster edit, panicking | an eighth `Fuzz*` (`FuzzNewlyAdded`) in `crafting_test.go` panicking unconditionally. Against the previous recipe (the seven hard-coded lines, the archive of `97999d05^` with the same target added) `just check-fuzz` passes, exit 0, which is the defect. Against the script it exits 1, naming `github.com/WisewareOrg/WiseKiosk/backend/internal/modules/crafting FuzzNewlyAdded failed`, on the seed corpus (`testing.go: panic: added target panics`), before any later target runs |
| Must fail | A panic in the shaping library, reachable from the tracked seed | `shapeCurrent` panics unconditionally after its nil-check. `just check-fuzz` exits 1 at `FuzzShape`: `failure while testing seed corpus entry`, `fuzzing process hung or terminated unexpectedly: exit status 2`, then `github.com/WisewareOrg/WiseKiosk/backend/internal/modules/weather FuzzShape failed`. The roster runs the other packages' targets first, so the run stops at the first failing target and runs none after it |
| Must fail | A hang in the shaping library, reachable from the tracked seed | `shapeCurrent` loops forever (`for {}`) after its nil-check. Exit 1, `weather_test.go` reports `FuzzShape did not return within 1s` (the 1.040s run), then `github.com/WisewareOrg/WiseKiosk/backend/internal/modules/weather FuzzShape failed` |
| Must fail | A hang in the shaping library, reachable only by mutation | `Shape` loops forever on an empty body, which the tracked seed never reaches. Exit 1 in 1.867s, and the crasher `testdata/fuzz/FuzzShape/caf81e9797b19c76` (`[]byte("")`) is written; replaying it with `go test -run=FuzzShape/caf81e9797b19c76` (no `-fuzz`) fails the same way, which is the shared `go` check's plain `go test ./...` catching a committed crasher as a regression |
| Must fail | A test file that does not compile | `zz_broken_test.go` in `crafting` referencing an undefined symbol. `go test -list` exits 1 and the script reports `go test -list exited 1; the roster is unmeasured:` followed by the compiler's `undefined: undefinedSymbol`; exit 1, and no `fuzz:` line is printed, so no target ran. It never reads as zero targets |
| Must fail | No fuzz target anywhere | every `func Fuzz` renamed `func Xuzz` in the backend tests (confirmed: no `^func Fuzz` left). Exit 1, `no fuzz target found; this ran nothing`, never a zero-count success |
| Must pass | A new clean target in a package outside the modules | `FuzzOutsideModules` in `internal/upstream`. It is run and counted: `8 fuzz target(s) over 4 package(s), 10s each` |
| Must pass | `FuzzShape` and `FuzzShapeX` in one package | a clean `FuzzShapeX` added beside weather's `FuzzShape`. Each runs once and Go reports no "matches more than one fuzz test", which an unanchored `-fuzz` pattern would trigger: `8 fuzz target(s) over 3 package(s), 10s each` |
| Must pass | The clean tree | `7 fuzz target(s) over 3 package(s), 10s each`. Two of the seven share the name `FuzzValidate` (weather, crafting); a roster keyed on the name alone would read 6 |

The record at `58e62ea` carried a row running each target at `-fuzztime 1s`; none is kept, because the
budget is one constant in the script and there is no second spelling to run.

**`FuzzShape`'s own throughput runs well below the other two targets', clean or not**, varying widely
run to run (single digits to low thousands of execs against `FuzzDecodeRequest`'s and
`FuzzValidate`'s consistent tens of thousands — as measured at `58e62ea`, where the clean-tree
run read 10 execs for `FuzzShape` against 205,250 and 317,853): `Shape` walks a far larger call graph (`shapeCurrent`, `shapeHourly`, `shapeDaily` and
their helpers) than `decodeRequest`'s two-field decode or `validate`'s two comparisons, so the
engine's own per-exec coverage bookkeeping costs more per call. Measured directly (`go test -bench`,
outside the fuzzing engine), `Shape` itself runs a single call in ~34µs — the gap is the engine's
overhead walking a bigger function, not the function being slow, and it is why the per-input budget
is generous against that measured cost rather than tuned to the fuzzer's own observed throughput.

**Known gaps.**

- **A hang inside the tracked seed corpus produces no committed regression entry.** Go writes a
  crasher only for an input its own search discovers; a hang the seed corpus itself reaches fails
  every run identically without one, which is sufficient (the fix removes the hang, not a corpus
  entry) but means the two must-fail hang rows above are asymmetric in what they leave behind.
- **The per-input deadline cannot tell a hang from a slow-but-finite computation.** A target that
  legitimately needs more than a second on some input fails exactly like a real hang.
- **`runWithin`'s goroutine outlives a failing test.** A genuine hang leaves its goroutine running for
  the life of the process — Go provides no way to kill one from outside — which is bounded by the
  process itself exiting at the end of the `go test` invocation, not by anything this check does.
