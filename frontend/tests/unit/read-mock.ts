import { onTestFinished, test, vi } from 'vitest';

import type { ModuleOptions } from '../../src/config/types';
import { REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';

/** One place's answer, given `afterMs` into its request on the mocked clock; with no reply, it is held until its deadline cuts it. */
export type Answer = { reply?: () => Response; afterMs?: number };

/** A place answered with no card. */
export const none: Answer = { reply: () => new Response(null, { status: 204 }) };
/** A place whose request is held until its deadline cuts it. */
export const never: Answer = {};
/** A place answered with `module`'s failure body at `status`. */
export const failing = (module: string, status = 502, message = 'down'): Answer => ({
  reply: () => Response.json({ module, cause: 'upstream-status', message }, { status }),
});
/** A place whose request throws what `reason` makes, as a network failure does. */
export const rejected = (reason: () => unknown): Answer => ({
  reply: () => {
    throw reason();
  },
});
export const network = () => new TypeError('network');
/** The reading a read hands the host over `entries`. */
export const reading = (...entries: unknown[]) => ({ status: 200, data: { entries } });
/** The platform's own base64 of `bytes`, as a payload carries a photo. */
export const base64 = (bytes: string) => Buffer.from(bytes).toString('base64');

const timedOut = () => new DOMException('the request’s deadline', 'TimeoutError');

/** A module's read as the host calls it. */
type Read = (config: ModuleOptions, options?: RequestInit) => Promise<unknown>;

/** The module's `photoBox` action, as the component applies it to its photo element. */
type PhotoBox = (element: HTMLElement, config: ModuleOptions) => { destroy?(): void } | void;

/** What a module gives its mock: its read, its photo-box action, how a request names its place, and the card a place answers unless told otherwise. */
export interface ReadMockOptions<Body> {
  /** The module's read, as the host calls it. */
  read: Read;
  photoBox: PhotoBox;
  keyOf(body: Body): string;
  defaultReply(key: string, pass: number, body: Body): Response;
}

/** The page's surroundings for one case: a mocked clock, its photo box, its route, its object URLs. */
export class ReadMock<Body> {
  /** Each place's answer, by key; a place with none answers `defaultReply` after `afterMs`, its photo new on each pass. */
  answers = new Map<string, Answer>();
  afterMs = 0;
  passes = 0;
  /** The document's font loading. */
  fonts = { ready: Promise.resolve() as Promise<unknown> };
  asked: Body[] = [];
  /** The requests the route holds unanswered, and the most it held at once. */
  outstanding = 0;
  peakOutstanding = 0;
  created: string[] = [];
  revoked: string[] = [];
  private element = { getBoundingClientRect: () => ({ width: 300.5, height: 200.5 }) } as HTMLElement;
  private mounted: { destroy?(): void } | void = undefined;
  private isMounted = false;

  constructor(private readonly options: ReadMockOptions<Body>) {}

  /** Installs the surroundings and registers their teardown for the end of the running test. */
  install() {
    onTestFinished(() => {
      vi.useRealTimers();
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    vi.stubGlobal('document', { fonts: this.fonts });
    vi.stubGlobal('devicePixelRatio', 1);
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const deadline = new AbortController();
      setTimeout(() => deadline.abort(timedOut()), ms);
      return deadline.signal;
    });
    vi.stubGlobal('fetch', async (_input: RequestInfo | URL, init?: RequestInit) => {
      const asked = JSON.parse(String(init?.body)) as Body;
      this.asked.push(asked);
      this.peakOutstanding = Math.max(this.peakOutstanding, ++this.outstanding);
      const key = this.options.keyOf(asked);
      const pass = this.passes;
      const answer = this.answers.get(key) ?? { afterMs: this.afterMs, reply: () => this.options.defaultReply(key, pass, asked) };
      await new Promise((resolve, reject) => {
        if (answer.reply) setTimeout(resolve, answer.afterMs ?? 0);
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason));
      }).finally(() => this.outstanding--);
      return answer.reply!();
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => this.created[this.created.push(`blob:test/${this.created.length}`) - 1]);
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => void this.revoked.push(url));
  }

  /** Stages the answer for one place, by its key. */
  answer(key: string, answer: Answer) {
    this.answers.set(key, answer);
  }

  /** Registers the photo element for `config`, as the component does when it mounts. */
  mount(config: ModuleOptions) {
    this.mounted = this.options.photoBox(this.element, config);
    this.isMounted = true;
  }

  /** Removes the photo element, as the component does when the module stands down. */
  standDown() {
    this.mounted?.destroy?.();
    this.isMounted = false;
  }

  /** Runs one whole read of `config` through the module's read as the host calls it, under a host signal its deadline aborts, and returns what it settled with or threw; the photo element is registered first unless `mounted` is false. */
  async pass(config: ModuleOptions, { mounted = true } = {}): Promise<unknown> {
    if (mounted && !this.isMounted) this.mount(config);
    this.passes++;
    const host = new AbortController();
    setTimeout(() => host.abort(), REQUEST_TIMEOUT_MS);
    const settled = this.options.read(config, { signal: host.signal }).catch((error: unknown) => error);
    await vi.runAllTimersAsync();
    return settled;
  }
}

/** Vitest's `it`, with `mock`: a ReadMock of `options`, installed for the test. */
export function readMockTest<Body>(options: ReadMockOptions<Body>) {
  return test.extend<{ mock: ReadMock<Body> }>({
    // eslint-disable-next-line no-empty-pattern -- Vitest requires the destructuring form even when a fixture depends on none of the others
    mock: async ({}, use) => {
      const mock = new ReadMock(options);
      mock.install();
      await use(mock);
    },
  });
}
