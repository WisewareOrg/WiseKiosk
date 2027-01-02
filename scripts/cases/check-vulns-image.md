# `check-vulns-image` (`scripts/vulns/check_vulns.py`)

The inputs this check has been run against, in both directions. What it *asserts* is
[`docs/CI.md`](../../docs/CI.md) § *Image vulnerabilities*'s and § *The exception register*'s;
how to run a case is [`../README.md`](../README.md)'s.

**No fixture is committed** — [ADR 0010 rev 3](../../docs/decisions/0010-runtime-materialised-gate-fixtures.md)
forbids a resolvable vulnerable artifact in the tracked tree. Every row below is a throwaway image
built at record time, run through the production script (`python3 scripts/vulns/check_vulns.py
--image <tag> --register <register>`) with `--image` pointed at it. The seed-image rows were run on 2027-01-01 with
Trivy 0.77.0, the `wisekiosk:citest` must-fail row with Trivy 0.74.0 (each the version `TRIVY_IMAGE` pinned then) and its must-pass row on 2027-01-02 with Trivy 0.77.0, against the local Docker daemon. The seed:

```
FROM alpine:3.10@sha256:451eee8bedcb2f029756dc3e9d73bab0e7943c1ac55cff3a4861c52a0fdd3e98
```

built with `docker buildx build --load --tag <seed-tag> <dir>`. That digest of `alpine:3.10` carries
one finding, `CVE-2021-36159` in `apk-tools` at `2.10.6-r0` (`Fixed Version: 2.10.7-r0`) — an OpenSSL-
era `apk` archive-handling out-of-bounds read, `CRITICAL`. The register rows below are the same seed
image with the register argument changed; nothing about the image itself varies.

| Direction | Case | Input |
|---|---|---|
| Must fail | The seed image, unregistered | the seed above, empty register (`[]`) — exits 1: `CVE-2021-36159 (apk-tools (2.10.6-r0)) is unregistered — trivy reports it` |
| Must pass | The seed image, every observed finding registered | `[{"advisory": "CVE-2021-36159", "no_fix_because": "t", "no_alternative_because": "t", "review_by": "<today+30d>"}]` — exits 0; `register=registered` |
| Must fail | An orphan entry | `[{"advisory": "CVE-9999-9999", "no_fix_because": "t", "no_alternative_because": "t", "review_by": "<today+30d>"}]`, an id Trivy does not report against the seed — exits 1: `register entry ('CVE-9999-9999') is an orphan — no finding this run reports matches it`, and `CVE-2021-36159` still fails unregistered |
| Must fail | An expired `review_by` | `[{"advisory": "CVE-2021-36159", "no_fix_because": "t", "no_alternative_because": "t", "review_by": "2020-01-01"}]` — exits 1: `register entry ('CVE-2021-36159'): review_by 2020-01-01 has passed (today is 2027-01-01)`, and the finding itself still fails, unregistered |
| Must fail | An entry with a field the register does not have | a registered entry also carrying `"scope": "image"` — exits 1: `register entry #0 carries unexpected field(s): scope` |
| Must fail | `wisekiosk:citest`, built from this branch with the `RUN apk upgrade --no-cache` line removed, empty register | the `Dockerfile`'s final stage without that line, otherwise unchanged, built and run through the production script — exits 1: `check-vulns (image): 20 problem(s):`, 10 distinct CVEs (`CVE-2026-14456`, `CVE-2026-14457`, `CVE-2026-18798`, `CVE-2026-54874`, `CVE-2026-63072`, `CVE-2026-63073`, `CVE-2026-63074`, `CVE-2026-63075`, `CVE-2026-63076`, `CVE-2026-75803`), each in both `libcrypto3` and `libssl3` at `3.5.7-r0` (1 `HIGH`, 3 `MEDIUM`, 6 `LOW`), none registered |
| Must pass | `wisekiosk:citest`, built from this branch's own head, empty register | `docker buildx build --load --tag wisekiosk:citest .` (`just check-image`'s own build step), then the production script against it — exits 0: `check-vulns (image): 0 finding(s) reported` and `check-vulns (image): no unregistered finding, register clean`; the `RUN apk upgrade --no-cache` line ahead of the trust-anchor install picks up Alpine's own fix for all ten CVEs above (`openssl` `3.5.8-r0` in the `alpine:3.24` main repository, against the `3.5.7-r0` the pinned base digest shipped) |

**The population above moves with Trivy's own vulnerability database**, downloaded fresh on every
run (no cache, per the ruling on #265 image vulnerability scan): this is the live tree rather than a fixed count, and a later run against the same digests can report
more or fewer findings as the database is updated.
