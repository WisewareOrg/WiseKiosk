# `check-footprint`

The inputs this check has been run against, in both directions. What it *asserts* is
[`docs/CI.md`](../../docs/CI.md) § *Backend footprint soak*'s, and what the soak guarantees is
[`docs/TESTING.md`](../../docs/TESTING.md)'s; how to run a case is [`../README.md`](../README.md)'s.

Each case is a `git archive` copy of the tracked tree with the working-tree `justfile` copied in over
it, seeded in place, and `just check-footprint` run inside the copy. Go 1.27.5.

| Direction | Case | Input |
|---|---|---|
| Must fail | A route that holds memory for every request | the camping route's `serve` appends a 64 KiB slice to a package variable — exits 1 after the soak's two minutes, `live heap rose 403.6% across the run, past the 10.0% the run allows` |
| Must pass | The tree at `0e873a85` | — |

**Known gap.** A `cmd` package holding no test passes: `go test` reports it as a non-failure. The
whole-tree discovery gate, `check-dead-test` ([cases](check-dead-test-py.md)), does not close that
either, since a deleted test is in no population.
