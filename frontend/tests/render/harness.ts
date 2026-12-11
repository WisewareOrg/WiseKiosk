import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { expect, test as base, type Locator, type Page } from '@playwright/test';
import istanbulLibCoverage, { type CoverageMap } from 'istanbul-lib-coverage';

import { LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import type { ModuleAnswer } from '../../src/lib/payload';

// A default import rather than the named one: this is a CommonJS package, and Playwright's own
// loader does not always detect `istanbul-lib-coverage`'s named exports as ESM ones.
const { createCoverageMap } = istanbulLibCoverage;

export { expect };

/**
 * Where each coverage-project worker writes its accumulated coverage, one file per worker
 * (`coverageMap`'s teardown below); `coverage-teardown.ts` merges every file here once all workers
 * have exited.
 */
export const RENDER_RAW_DIR = fileURLToPath(new URL('../../coverage/render/raw', import.meta.url));

/** Whether the running test is the render tier's coverage project (`playwright.coverage.config.ts`). */
function underCoverageProject(): boolean {
  return base.info().config.configFile?.endsWith('playwright.coverage.config.ts') ?? false;
}

/**
 * The coverage-project `page`s currently under test, each to the worker's one accumulating
 * `CoverageMap`. A page's entry is what tells `render` to collect for this test at all —
 * `check-render`/`check-render-policy` never populate it, so `window.__coverage__` is never even
 * read there.
 */
const collectingPages = new WeakMap<Page, CoverageMap>();

/**
 * The coverage-project `page`s that have already navigated once. `render` reads and merges
 * `window.__coverage__` before every navigation but the first, rather than the fixture reading it
 * only once at the test's end: `vite-plugin-istanbul`'s counters live on the page's own `window`,
 * which a fresh `page.goto()` replaces with a fresh, zeroed one — a test comparing two
 * configurations navigates more than once, and only the merge before each further navigation keeps
 * the earlier one's coverage from being overwritten rather than added to.
 */
const navigatedPages = new WeakSet<Page>();

/** Reads the page's current `window.__coverage__`, if any, and folds it into `coverageMap`. */
async function collectFromPage(page: Page, coverageMap: CoverageMap): Promise<void> {
  const raw = await page.evaluate(() => (window as unknown as { __coverage__?: object }).__coverage__);
  if (raw) {
    coverageMap.merge(raw as Parameters<CoverageMap['merge']>[0]);
  }
}

const STATE_MARKERS = [
  'data-backend-unreachable',
  'data-module-faulted',
  'data-module-loading',
  'data-module-unavailable',
  'data-configuration-error',
];

/** The watch `render` leaves on the page's `window`. */
type ChurnWatchWindow = { churnWatch?: { take(): string[]; stop(): void } };

/**
 * Observes `#app` for elements added or removed. One delivery of records is one batch, and a batch
 * adding or removing an element that is, or contains, a state marker is excused whole.
 */
function watchApp(markers: string[]): void {
  const excusing = markers.map((marker) => `[${marker}]`).join(',');
  const log: string[] = [];
  const tally = (records: MutationRecord[]): void => {
    const elements: [string, Element][] = [];
    for (const record of records) {
      for (const node of record.addedNodes) if (node instanceof Element) elements.push(['+', node]);
      for (const node of record.removedNodes) if (node instanceof Element) elements.push(['-', node]);
    }
    if (elements.some(([, element]) => element.matches(excusing) || element.querySelector(excusing))) {
      return;
    }
    for (const [sign, element] of elements) {
      const hooks = element.getAttributeNames().filter((name) => name.startsWith('data-'));
      log.push(`${sign}${element.localName}${hooks.map((name) => `[${name}]`).join('')}`);
    }
  };
  const observer = new MutationObserver(tally);
  observer.observe(document.querySelector('#app') as Node, { childList: true, subtree: true });
  (window as ChurnWatchWindow).churnWatch = {
    take: () => {
      tally(observer.takeRecords());
      return log.splice(0);
    },
    stop: () => {
      tally(observer.takeRecords());
      observer.disconnect();
    },
  };
}

/** What the current document's watch recorded since the last take, and clears it. */
export async function takeChurnRecord(page: Page): Promise<string[]> {
  return page.evaluate(() => (window as ChurnWatchWindow).churnWatch?.take() ?? []);
}

/** Stops the watch, keeping what it recorded, then runs the app's own teardown. */
export async function unmountApp(page: Page): Promise<void> {
  await page.evaluate(() => (window as ChurnWatchWindow).churnWatch?.stop());
  // A string rather than a function: `import('/src/main.ts')` is an absolute browser-served path,
  // not one `tsc` can resolve as a module specifier of this file's own.
  await page.evaluate("import('/src/main.ts').then((main) => main.unmount(main.default))");
}

/**
 * `test`, registering the page for per-navigation coverage collection under the coverage project
 * only. One `CoverageMap` per worker, written to its own file in `RENDER_RAW_DIR` at worker
 * teardown; `coverage-teardown.ts` merges every worker's file into one report once all of them have
 * exited.
 *
 * It also fails any test in which an element was added to or removed from `#app` after `render`
 * settled, outside a batch carrying a `STATE_MARKERS` element (TST117). `takeChurnRecord` reads that
 * record for a test to judge itself; `unmountApp` stops the watch before tearing the app down.
 */
export const test = base.extend<
  { collectPageCoverage: void; churn: void },
  { coverageMap: CoverageMap | undefined }
>({
  coverageMap: [
    // eslint-disable-next-line no-empty-pattern -- Playwright requires the destructuring form even when a fixture depends on none of the others
    async ({}, use, workerInfo) => {
      if (!underCoverageProject()) {
        await use(undefined);
        return;
      }
      const map = createCoverageMap({});
      await use(map);
      await mkdir(RENDER_RAW_DIR, { recursive: true });
      await writeFile(
        path.join(RENDER_RAW_DIR, `worker-${workerInfo.workerIndex}.json`),
        JSON.stringify(map.data),
      );
    },
    { scope: 'worker' },
  ],

  collectPageCoverage: [
    async ({ page, coverageMap }, use) => {
      if (!coverageMap) {
        await use();
        return;
      }
      collectingPages.set(page, coverageMap);
      await use();
      await collectFromPage(page, coverageMap);
      collectingPages.delete(page);
      navigatedPages.delete(page);
    },
    { auto: true },
  ],

  churn: [
    async ({ page }, use) => {
      await use();
      const churned = await takeChurnRecord(page);
      if (churned.length > 0) {
        throw new Error(
          `element(s) added or removed by an update that changed no state (TST117):\n  ${churned.join('\n  ')}\n` +
            `An update that changes state is excused only by adding or removing an element carrying one of: ` +
            STATE_MARKERS.join(', '),
        );
      }
    },
    { auto: true },
  ],
});

/** A configuration the page is driven with, in the shape `config.json` carries. */
export interface Fixture {
  modules: { region: string; module: string; options?: Record<string, unknown> }[];
  edge_band?: number;
}

/** What a fixture puts on screen: the frame, or the report of why there is none. */
export type Rendered = 'frame' | 'configuration-error';

/** How the backend answers the page's liveness ask: serving, or gone. */
export type Liveness = 'ok' | 'abort';

/**
 * Answers the page's liveness ask from inside the page. Serialised into it, so it reaches nothing
 * declared out here and spells the path itself. The first call over a document is what patches
 * `fetch`; every call sets the answer that patch gives, which is what makes a later one a change of
 * answer rather than a second patch. The served answer carries no body, because the schema declares
 * none and the generated client parses whatever one it is handed, and `abort` rejects with the
 * `TypeError` a refused connection rejects with.
 */
function answerLiveness(liveness: Liveness): void {
  const held = window as unknown as { livenessAnswer?: Liveness; fetch: typeof fetch };
  const patched = held.livenessAnswer !== undefined;
  held.livenessAnswer = liveness;
  if (patched) {
    return;
  }
  const asked = held.fetch;
  held.fetch = (input, init) => {
    const url = new URL(input instanceof Request ? input.url : String(input), location.href);
    if (url.pathname !== '/healthz') {
      return asked(input, init);
    }
    return held.livenessAnswer === 'ok'
      ? Promise.resolve(new Response(null, { status: 200 }))
      : Promise.reject(new TypeError('Failed to fetch'));
  };
}

/**
 * Answers the page's liveness ask, `abort` being the connection failing the way a stopped service
 * fails it. Calling this again over a served page is what induces the transition a test asserts: the
 * init script carries the answer across the navigation `render` makes, and the evaluation sets it on
 * a document already loaded, so a test stages the state either side of the load. Init scripts run in
 * the order they were registered, so the last call decides.
 *
 * Answered in the page rather than from a route because the shell measures its own deadline with
 * `AbortSignal.timeout`, which `page.clock` fakes: a deadline in driven time against an answer
 * travelling to a route handler and back in real time is missed under load, which stands the backend
 * down and back up under a test measuring something else. An answer given here settles in a
 * microtask of the clock the deadline is read from, so it cannot be stranded.
 */
export async function serveLiveness(page: Page, liveness: Liveness): Promise<void> {
  await page.addInitScript(answerLiveness, liveness);
  await page.evaluate(answerLiveness, liveness);
}

/**
 * Console text a page serving a response header wrong would print: a rejected
 * Content-Security-Policy directive, or a Permissions-Policy feature the browser does not
 * recognise (#266 security response headers).
 */
export const POLICY_VIOLATION = /Content Security Policy|Permissions-Policy|Unrecognized feature/;

/**
 * The console messages of a rejected directive or unrecognised feature the page raises from now on,
 * collected as they arrive. `render` reads it only until it settles; a test whose content arrives
 * after that reads it itself.
 */
export function watchPolicyViolations(page: Page): string[] {
  const violations: string[] = [];
  page.on('console', (message) => {
    if (POLICY_VIOLATION.test(message.text())) {
      violations.push(message.text());
    }
  });
  return violations;
}

/** Whether the running test is the render tier's policy project (`playwright.policy.config.ts`). */
function underPolicyProject(): boolean {
  return test.info().config.configFile?.endsWith('playwright.policy.config.ts') ?? false;
}

/**
 * Serves `fixture` as the configuration and waits for the frame to be laid out. The configuration is
 * fulfilled from the test rather than written to disk, so one server serves every fixture and each
 * test states the configuration it is asserting against. The backend answers the liveness ask unless
 * a test says otherwise, so a fixture not asserting the unreachable state never raises one.
 *
 * Under the policy project this also asserts the page raised no console warning of a rejected
 * directive or an unrecognised feature.
 */
export async function render(
  page: Page,
  fixture: unknown,
  expected: Rendered = 'frame',
  {
    healthz = 'ok',
    configResponse,
  }: { healthz?: Liveness; configResponse?: { status: number; body: string } } = {},
): Promise<void> {
  const underPolicy = underPolicyProject();
  const violations = underPolicy ? watchPolicyViolations(page) : [];

  const coverageMap = collectingPages.get(page);
  if (coverageMap) {
    if (navigatedPages.has(page)) {
      // Folds in whatever the page already did under a previous `render` call in this same test —
      // the navigation below replaces `window.__coverage__` with a fresh, zeroed one, which would
      // otherwise lose it rather than add to it.
      await collectFromPage(page, coverageMap);
    }
    navigatedPages.add(page);
  }

  // Matched as a glob rather than by importing `CONFIGURATION_URL`: a spec file runs in Node, and
  // that constant's module reaches the validator's virtual module, which only Vite can resolve. The
  // two spellings are held together by construction — disagree and the frame never renders, failing
  // every test in the tier rather than one.
  //
  // `configResponse` serves a raw status and body in place of `fixture` — a fixture is always a
  // valid JSON document served at 200, so it cannot stand for the ask itself failing (a status the
  // backend never serves for this path, or a body that is not JSON at all).
  await page.route('**/config.json', (route) =>
    configResponse
      ? route.fulfill({ status: configResponse.status, body: configResponse.body })
      : route.fulfill({ contentType: 'application/json', body: JSON.stringify(fixture) }),
  );
  await serveLiveness(page, healthz);
  await page.goto('/');
  const settled =
    expected === 'frame' ? page.locator('[data-frame]') : page.locator('[data-configuration-error]');
  await expect(settled).toBeVisible();
  // The bundled face is loaded blocking, so text is not laid out at its final size until it arrives.
  await page.evaluate(() => document.fonts.ready);
  await page.evaluate(watchApp, STATE_MARKERS);

  if (underPolicy) {
    expect(violations, JSON.stringify(violations, null, 2)).toHaveLength(0);
  }
}

/**
 * Puts the browser host's clock under the test's control, paused at `when`. Installed before any
 * navigation, because it is delivered as an init script and a document already loaded has the real
 * one; it survives the navigations `render` makes afterwards. A paused clock stands still until a
 * test advances it with `page.clock.runFor` (or moves it with `page.clock.setSystemTime`), which is
 * what lets a check assert over an advancing clock without waiting for real seconds — and what makes
 * the value on screen attributable to this clock rather than to whatever the runner's own happened to
 * read.
 */
export async function holdHostClock(page: Page, when: Date): Promise<void> {
  await page.clock.pauseAt(when);
}

/**
 * Advances the held clock by `ms`, in steps short enough that an ask in flight is answered before the
 * deadline it is measured against.
 *
 * One `runFor` over a long span fires every timer in that span before any ask those timers issued can
 * be answered from the runner, and `page.clock` fakes `AbortSignal.timeout`, so an ask carrying one
 * has its deadline measured in that same driven time and meets it unanswered. A case advancing time
 * in a single jump then measures the page recovering from that rather than the cadence it is about,
 * and passes whether or not the cadence works at all. The liveness ask is not among them, being
 * answered in the page (`serveLiveness`); a module's read is, and the deadline it is held to is the
 * module's own read timeout.
 *
 * The step is taken from the shorter of the deadlines the page holds under the fake clock —
 * liveness's and a module read's — rather than written here as a figure of its own, so an ask kept
 * inside either is inside every other, and a change to either timeout carries to this by itself.
 */
export async function advanceHostClock(page: Page, ms: number): Promise<void> {
  const step = Math.max(1, Math.floor(Math.min(LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS) / 2));
  for (let advanced = 0; advanced < ms; advanced += step) {
    await page.clock.runFor(Math.min(step, ms - advanced));
  }
}

/** What a served module route was handed, for a test to read the ask back off. */
export interface Served {
  /** Every ask this stub answered, path and query, in the order it answered them. */
  readonly urls: string[];
  /** The body each of those asks carried, at the same index as its entry above. */
  readonly bodies: unknown[];
}

/**
 * Answers the module data routes with whatever `answer` makes of each ask. One glob over every such
 * route rather than one per module, because the harness is shared framework code
 * (docs/contracts/module-contract.md § Dependency direction). What distinguishes one module's ask
 * from another's is therefore the ask itself: `answer` is handed the parsed URL and the parsed
 * request body, which is also how two placements at two locations get two answers from one
 * registration — a module data route carries what it is asked about in its body.
 *
 * Registered before `render`, since the component asks on mount and a route added after the
 * navigation misses that first ask. Playwright matches routes most-recently-registered first, so
 * calling this again over a served page is what changes the answer a later poll receives — the
 * transition a freshness case asserts, driven by the clock rather than by waiting.
 *
 * The record is what proves the ask carried what the configuration said, and it is kept here because
 * `asksBeyondTheShell` reads paths alone and never sees a body at all. Paths and queries are recorded
 * rather than whole URLs: the origin is the tier's own dev server, which is not what any case is
 * asserting.
 */
export async function serveModuleData(
  page: Page,
  answer: (asked: URL, body: unknown) => ModuleAnswer,
): Promise<Served> {
  const urls: string[] = [];
  const bodies: unknown[] = [];
  await page.route('**/api/*', async (route) => {
    const asked = new URL(route.request().url());
    const body: unknown = route.request().postDataJSON();
    urls.push(`${asked.pathname}${asked.search}`);
    bodies.push(body);
    const answered = answer(asked, body);
    await route.fulfill({
      status: answered.status,
      contentType: 'application/json',
      body: JSON.stringify(answered.data),
    });
  });
  return { urls, bodies };
}

/** What the page asked for, and what it opened, while a test watched. */
export interface Traffic {
  /** Every request the page issued, by URL and by the kind of thing that issued it. */
  readonly requests: { url: string; resourceType: string }[];
  /** Every WebSocket the page opened, by URL. */
  readonly channels: string[];
}

/**
 * Watches what the page asks for from here on, so a test can assert an absence over it. Registered
 * before `render`, since a listener added after the navigation misses everything the load did.
 *
 * The reading is bounded by construction and deliberately so: it sees requests the browser makes and
 * WebSockets it opens, and a delivery mechanism outside both — anything already in the bundle, or a
 * channel Playwright does not surface — is outside what an assertion over it can claim. That bound
 * is the one the verification items using this already state for themselves.
 */
export function watchTraffic(page: Page): Traffic {
  const requests: { url: string; resourceType: string }[] = [];
  const channels: string[] = [];
  page.on('request', (request) =>
    requests.push({ url: request.url(), resourceType: request.resourceType() }),
  );
  page.on('websocket', (socket) => channels.push(socket.url()));
  return { requests, channels };
}

/**
 * The resource types a page uses to ask a server for data, as against the ones that fetch the bundle
 * itself. `eventsource` is among them because a server-sent-events stream is a request of this kind
 * rather than a WebSocket, and it is exactly the shape a module would take a pushed value over.
 */
export const ASKING_RESOURCE_TYPES = new Set(['fetch', 'xhr', 'eventsource']);

/**
 * The paths the page shell asks for on its own account: its configuration, once at mount, and the
 * backend's liveness, on the shell's own interval. Every other ask is some module's. The liveness ask
 * is answered inside the page (`serveLiveness`), so it reaches no listener `watchTraffic` holds; it is
 * named here regardless, so what is left over is attributable to a module whether or not it does.
 */
export const SHELL_PATHS = new Set(['/config.json', '/healthz']);

/** Every ask that was not the shell's own, by path — what is left is attributable to a module. */
export function asksBeyondTheShell(traffic: Traffic): string[] {
  return traffic.requests
    .filter((request) => ASKING_RESOURCE_TYPES.has(request.resourceType))
    .map((request) => new URL(request.url).pathname)
    .filter((path) => !SHELL_PATHS.has(path));
}

/**
 * Every channel the page opened that the tier did not open on its own account. The tier is served by
 * a dev server, and its injected client holds one WebSocket at the served root carrying a handshake
 * token; that one is excepted, by its host, its path and its token together, and it is the only
 * exception — a channel a module opens addresses a route, so it is left over rather than absorbed.
 * The exception is by shape rather than by counting, so a second channel of any kind still shows up.
 *
 * `served` is where the tier is served from; without it nothing is excepted, which fails loud rather
 * than absorbing a channel whose origin could not be checked.
 */
export function channelsBeyondTheTier(traffic: Traffic, served?: string): string[] {
  const host = served === undefined ? undefined : new URL(served).host;
  return traffic.channels.filter((channel) => {
    const opened = new URL(channel);
    return !(
      opened.host === host &&
      opened.pathname === '/' &&
      opened.searchParams.has('token')
    );
  });
}

/** A rendered box, in CSS pixels relative to the viewport. */
export interface Box {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

/** Every laid-out region, by name, with the box the browser gave it. */
export async function regionBoxes(page: Page): Promise<Map<string, Box>> {
  const measured = await page.evaluate(() =>
    [...document.querySelectorAll('[data-region]')].map((element) => {
      const box = element.getBoundingClientRect();
      return {
        region: element.getAttribute('data-region') ?? '',
        box: { left: box.left, top: box.top, right: box.right, bottom: box.bottom },
      };
    }),
  );
  return new Map(measured.map(({ region, box }) => [region, box]));
}

/** The box the browser gave `locator`, which must be laid out. */
export async function boxOf(locator: Locator): Promise<Box> {
  const box = await locator.boundingBox();
  expect(box, 'laid out').not.toBeNull();
  return { left: box!.x, top: box!.y, right: box!.x + box!.width, bottom: box!.y + box!.height };
}

/** Waits until every image `locator` matches has decoded, so a layout read is not of a frame still waiting on one. */
export async function imagesDecoded(locator: Locator): Promise<void> {
  await expect
    .poll(
      () => locator.evaluateAll((images) => images.every((image) => (image as HTMLImageElement).naturalWidth > 0)),
      'every matched image decodes',
    )
    .toBe(true);
}

/**
 * Whether two boxes share any area. Touching edges are not an overlap, and a tolerance absorbs the
 * sub-pixel geometry a fractional viewport division produces.
 */
export function overlaps(a: Box, b: Box, tolerance = 0.5): boolean {
  return (
    a.left < b.right - tolerance &&
    b.left < a.right - tolerance &&
    a.top < b.bottom - tolerance &&
    b.top < a.bottom - tolerance
  );
}

/**
 * What a design token resolves to on the page, in pixels. A token is a viewport-relative length, so
 * the figure is whatever this viewport makes of it; a probe is laid out with the token as its width
 * and read back, which is the one route that resolves `var()` and the unit alike.
 */
export async function tokenPx(page: Page, token: `--${string}`): Promise<number> {
  return page.evaluate((name) => {
    const probe = document.createElement('div');
    probe.style.cssText = `position:absolute;visibility:hidden;width:var(${name});height:0`;
    document.body.appendChild(probe);
    const resolved = probe.getBoundingClientRect().width;
    probe.remove();
    return resolved;
  }, token);
}
