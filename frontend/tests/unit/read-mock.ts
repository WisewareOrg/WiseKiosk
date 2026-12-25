import { onTestFinished, type TestAPI, test, vi } from 'vitest';

import type { ModuleOptions } from '../../src/config/types';
import { REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';

/**
 * One place's answer, given `afterMs` into its request on the mocked clock; with no reply, it is held
 * until its deadline cuts it.
 */
export interface Answer {
  reply?: () => Response;
  afterMs?: number;
}

/** The reply of a place with no card. */
function noCard(): Response {
  return new Response(null, { status: 204 });
}

/** A place answered with no card. */
export const none: Answer = { reply: noCard };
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
/** A network failure, as a request that never reached its place throws. */
export const network = (): TypeError => new TypeError('network');
/** The reading a read hands the host over `entries`. */
export const reading = (...entries: unknown[]): { status: number; data: { entries: unknown[] } } => ({
  status: 200,
  data: { entries },
});
/** The platform's own base64 of `bytes`, as a payload carries a photo. */
export const base64 = (bytes: string): string => Buffer.from(bytes).toString('base64');

const timedOut = (): DOMException => new DOMException('the request’s deadline', 'TimeoutError');

/** A module's read as the host calls it. */
export type Read = (config: ModuleOptions, options?: RequestInit) => Promise<unknown>;

/** The module's `photoBox` action, as the component applies it to its photo element. */
export type PhotoBox = (element: HTMLElement, config: ModuleOptions) => unknown;

/**
 * What a module gives its mock: its read, its photo-box action, how a request names its place, and the
 * card a place answers unless told otherwise.
 */
export interface ReadMockOptions<Body> {
  /** The module's read, as the host calls it. */
  read: Read;
  photoBox: PhotoBox;
  keyOf(body: Body): string;
  defaultReply(key: string, pass: number, body: Body): Response;
}

/** The page's surroundings for one case: a mocked clock, its photo box, its route, its object URLs. */
export class ReadMock<Body> {
  /** Each place's answer, by key; a place with none answers `defaultReply` at once, its photo new on each pass. */
  answers: Map<string, Answer> = new Map<string, Answer>();
  passes = 0;
  /** The document's font loading. */
  fonts: { ready: Promise<unknown> } = { ready: Promise.resolve() };
  asked: Body[] = [];
  created: string[] = [];
  revoked: string[] = [];
  /** The box the photo element is drawn in, as the page measures it. */
  box: { width: number; height: number } = { width: 300.5, height: 200.5 };
  private readonly element: HTMLElement;
  private mounted: unknown;
  private isMounted = false;
  private readonly options: ReadMockOptions<Body>;

  constructor(options: ReadMockOptions<Body>) {
    this.options = options;
    const element: unknown = { getBoundingClientRect: () => this.box };
    this.element = element as HTMLElement;
  }

  /** Installs the surroundings and registers their teardown for the end of the running test. */
  install(): void {
    onTestFinished(() => {
      vi.useRealTimers();
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    vi.stubGlobal('document', { fonts: this.fonts });
    vi.stubGlobal('devicePixelRatio', 1);
    // A reply due at the deadline loses to it: the mock's stipulation. A network reply's order at the
    // deadline is not observable, and Chromium orders two timers the other way.
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const deadline = new AbortController();
      setTimeout(() => {
        deadline.abort(timedOut());
      }, ms);
      return deadline.signal;
    });
    vi.stubGlobal('fetch', async (_input: RequestInfo | URL, init?: RequestInit) => {
      const asked = JSON.parse(init?.body as string) as Body;
      this.asked.push(asked);
      const key = this.options.keyOf(asked);
      const pass = this.passes;
      const answer = this.answers.get(key) ?? { reply: () => this.options.defaultReply(key, pass, asked) };
      await new Promise((resolve, reject) => {
        if (answer.reply) setTimeout(resolve, answer.afterMs ?? 0);
        init?.signal?.addEventListener('abort', () => {
          reject(init.signal?.reason as Error);
        });
      });
      return answer.reply!();
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => {
      const url = `blob:test/${String(this.created.length)}`;
      this.created.push(url);
      return url;
    });
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => {
      this.revoked.push(url);
    });
  }

  /** Stages the answer for one place, by its key. */
  answer(key: string, answer: Answer): void {
    this.answers.set(key, answer);
  }

  /** Registers the photo element for `config`, as the component does when it mounts. */
  mount(config: ModuleOptions): void {
    this.mounted = this.options.photoBox(this.element, config);
    this.isMounted = true;
  }

  /** Removes the photo element, as the component does when the module stands down. */
  standDown(): void {
    (this.mounted as { destroy?: () => void } | undefined)?.destroy?.();
    this.isMounted = false;
  }

  /**
   * Runs one whole read of `config` through the module's read as the host calls it, under a host signal
   * its deadline aborts, and returns what it settled with or threw; the photo element is registered
   * first unless `mounted` is false.
   */
  async pass(config: ModuleOptions, { mounted = true }: { mounted?: boolean } = {}): Promise<unknown> {
    if (mounted && !this.isMounted) this.mount(config);
    this.passes++;
    const host = new AbortController();
    setTimeout(() => {
      host.abort();
    }, REQUEST_TIMEOUT_MS);
    const settled = this.options.read(config, { signal: host.signal }).catch((error: unknown) => error);
    await vi.runAllTimersAsync();
    return settled;
  }
}

/** Vitest's `it`, with `mock`: a ReadMock of `options`, installed for the test. */
export function readMockTest<Body>(options: ReadMockOptions<Body>): TestAPI<{ mock: ReadMock<Body> }> {
  return test.extend<{ mock: ReadMock<Body> }>({
    // eslint-disable-next-line no-empty-pattern -- Vitest requires the destructuring form of a fixture's arguments.
    mock: async ({}, use) => {
      const mock = new ReadMock(options);
      mock.install();
      await use(mock);
    },
  });
}
