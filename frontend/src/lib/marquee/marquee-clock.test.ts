import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { createMarqueeClock, HOLD_END_S, HOLD_HOME_S, MARQUEE_PX_PER_S } from './marquee-clock';

/** The loop's lifecycle, which a render cannot see: a leaked frame loop looks like a stopped
    one. */

interface MockFrames {
  readonly queued: Map<number, FrameRequestCallback>;
  readonly cancelled: number[];
  runOneFrame(nowMs?: number): void;
}

let frames: MockFrames;
let realRaf: typeof globalThis.requestAnimationFrame;
let realCaf: typeof globalThis.cancelAnimationFrame;

function installMockFrames(): MockFrames {
  const queued = new Map<number, FrameRequestCallback>();
  const cancelled: number[] = [];
  let nextHandle = 1;

  globalThis.requestAnimationFrame = (callback: FrameRequestCallback): number => {
    const handle = nextHandle++;
    queued.set(handle, callback);
    return handle;
  };
  globalThis.cancelAnimationFrame = (handle: number): void => {
    cancelled.push(handle);
    queued.delete(handle);
  };

  return {
    queued,
    cancelled,
    runOneFrame(nowMs = performance.now()) {
      // One in flight at a time by construction: `step` requests the next only as it returns.
      const [handle, callback] = [...queued.entries()][0] ?? [];
      if (handle === undefined || callback === undefined) {
        throw new Error('no animation frame in flight');
      }
      queued.delete(handle);
      callback(nowMs);
    },
  };
}

/** A column mocks its own `scrollLeft` and nothing else — the one property the loop writes. */
class ColumnMock {
  scrollLeft = 0;
  scrollWidth: number;
  clientWidth: number;

  constructor(scrollWidth = 0, clientWidth = 0) {
    this.scrollWidth = scrollWidth;
    this.clientWidth = clientWidth;
  }
}

function aColumn(): HTMLElement {
  return new ColumnMock() as unknown as HTMLElement;
}

beforeEach(() => {
  realRaf = globalThis.requestAnimationFrame;
  realCaf = globalThis.cancelAnimationFrame;
  frames = installMockFrames();
  // The fonts stay out: what their arrival does is read where there is layout (marquee.spec.ts).
  vi.stubGlobal('document', { fonts: { ready: new Promise(() => undefined) } });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  globalThis.requestAnimationFrame = realRaf;
  globalThis.cancelAnimationFrame = realCaf;
});

describe('register', () => {
  it('starts the loop on the first column, and does not start a second for the next', () => {
    const { register } = createMarqueeClock();

    register(aColumn(), 100);
    expect(frames.queued.size, 'the first registration puts one frame in flight').toBe(1);

    register(aColumn(), 100);
    expect(frames.queued.size, 'the second joins the loop already running rather than starting its own').toBe(1);
  });

  it('takes a new distance for a column already held, so a re-measured column travels to its new end', () => {
    vi.spyOn(performance, 'now').mockReturnValue(10_000);
    const { register } = createMarqueeClock();
    const column = aColumn();
    register(column, 100);
    frames.runOneFrame(10_000 + (HOLD_HOME_S + 100 / MARQUEE_PX_PER_S) * 1000);
    expect(column.scrollLeft, 'held at its first end').toBe(100);

    register(column, 200);
    frames.runOneFrame(10_000 + (HOLD_HOME_S + 200 / MARQUEE_PX_PER_S) * 1000);

    expect(column.scrollLeft, 'the travel now ends at the new distance, not the stale one').toBe(200);
    expect(frames.queued.size, 're-registering starts no second loop').toBe(1);
  });
});

describe('unregister', () => {
  it('cancels the loop with the last column, leaving no frame callback running', () => {
    const { register, unregister } = createMarqueeClock();
    const column = aColumn();

    register(column, 100);
    const inFlight = [...frames.queued.keys()][0];

    unregister(column);

    expect(frames.cancelled, 'the frame the loop held is the one cancelled').toEqual([inFlight]);
    expect(frames.queued.size, 'and nothing is left in flight behind a torn-down placement').toBe(0);
  });

  it('leaves the loop running while any other column is still registered', () => {
    const { register, unregister } = createMarqueeClock();
    const staying = aColumn();
    const leaving = aColumn();
    register(staying, 100);
    register(leaving, 100);

    unregister(leaving);

    expect(frames.cancelled, 'no frame is cancelled while a column still needs one').toEqual([]);
    expect(frames.queued.size, 'the loop is still in flight').toBe(1);
  });

  it('returns a dropped column home', () => {
    const { register, unregister } = createMarqueeClock();
    const column = aColumn();
    register(column, 100);
    frames.runOneFrame(performance.now() + 4000);
    expect(column.scrollLeft, 'the column has left home before it is dropped').toBeGreaterThan(0);

    unregister(column);

    expect(column.scrollLeft, 'a dropped column is put back rather than left mid-scroll').toBe(0);
  });

  it('does nothing for a column it never held, the loop included', () => {
    const { register, unregister } = createMarqueeClock();
    register(aColumn(), 100);

    unregister(aColumn());

    expect(frames.cancelled, 'an unheld column cancels nothing').toEqual([]);
    expect(frames.queued.size, 'and leaves the loop in flight for the column that is held').toBe(1);
  });

  it('starts a fresh loop when a column registers after the last one left', () => {
    const { register, unregister } = createMarqueeClock();
    const first = aColumn();
    register(first, 100);
    unregister(first);
    expect(frames.queued.size).toBe(0);

    const second = aColumn();
    register(second, 100);

    expect(frames.queued.size, 'the loop runs again for a column registered after the teardown').toBe(1);
  });
});

describe('createMarqueeClock', () => {
  it('keeps two instances independent: their loops, their columns and their cycle starts', () => {
    vi.spyOn(performance, 'now').mockReturnValue(10_000);
    const first = createMarqueeClock();
    const second = createMarqueeClock();
    const firstColumn = aColumn();
    const secondColumn = aColumn();
    first.register(firstColumn, 100);
    second.register(secondColumn, 100);
    expect(frames.queued.size, 'each instance runs a loop of its own').toBe(2);

    // Only the first restarts its cycle, so only its column is back in the opening hold.
    vi.spyOn(performance, 'now').mockReturnValue(10_000 + 5000);
    first.start();
    const sampleMs = 10_000 + (HOLD_HOME_S + 1) * 1000;
    frames.runOneFrame(sampleMs);
    frames.runOneFrame(sampleMs);
    expect(firstColumn.scrollLeft, 'the instance that restarted is held home').toBe(0);
    expect(secondColumn.scrollLeft, 'the other keeps the cycle it began with').toBe(MARQUEE_PX_PER_S);

    first.unregister(firstColumn);
    expect(frames.cancelled.length, 'the first instance cancels its own loop').toBe(1);
    expect(frames.queued.size, 'and the second instance’s loop is still in flight').toBe(1);
    first.unregister(secondColumn);
    expect(secondColumn.scrollLeft, 'an instance cannot drop a column another instance holds').toBe(MARQUEE_PX_PER_S);
  });

  it('starts every column of one instance together and advances them at the same pace', () => {
    const clock = createMarqueeClock();
    const first = aColumn();
    const second = aColumn();
    vi.spyOn(performance, 'now').mockReturnValue(10_000);
    clock.register(first, 300);
    // Joins mid-loop, so it takes the cycle in flight rather than starting its own.
    vi.spyOn(performance, 'now').mockReturnValue(10_700);
    clock.register(second, 200);

    frames.runOneFrame(10_000 + HOLD_HOME_S * 1000 - 100);
    expect([first.scrollLeft, second.scrollLeft], 'both are held home through the one opening hold').toEqual([0, 0]);

    frames.runOneFrame(10_000 + (HOLD_HOME_S + 1) * 1000);
    expect([first.scrollLeft, second.scrollLeft], 'a second into the pass, both a second of travel along').toEqual([
      MARQUEE_PX_PER_S,
      MARQUEE_PX_PER_S,
    ]);
  });

  it('runs one column through the whole cycle — held home, one steady pass, held at the end, then home', () => {
    const clock = createMarqueeClock();
    const column = aColumn();
    const distance = 90;
    const moveSeconds = distance / MARQUEE_PX_PER_S;
    vi.spyOn(performance, 'now').mockReturnValue(10_000);
    clock.register(column, distance);
    const at = (seconds: number): number => {
      frames.runOneFrame(10_000 + seconds * 1000);
      return column.scrollLeft;
    };

    expect(at(HOLD_HOME_S - 0.2), 'still home through the opening hold').toBe(0);
    expect(at(HOLD_HOME_S + 1), 'a second into the pass, a second of travel').toBe(MARQUEE_PX_PER_S);
    expect(at(HOLD_HOME_S + 2), 'two seconds in, twice that').toBe(2 * MARQUEE_PX_PER_S);
    expect(at(HOLD_HOME_S + moveSeconds + HOLD_END_S / 2), 'held at the end of the travel, not past it').toBe(distance);
    expect(at(HOLD_HOME_S + moveSeconds + HOLD_END_S + 0.3), 'home once the end hold is over').toBe(0);
  });
});

/** A text node under `column`, mocking only the attribute calls the action makes, which `attributes` records. */
function aText(column: ColumnMock | null): { node: HTMLElement; attributes: Set<string> } {
  const attributes = new Set<string>();
  const node = {
    parentElement: column,
    setAttribute: (name: string) => attributes.add(name),
    removeAttribute: (name: string) => attributes.delete(name),
  };
  return { node: node as unknown as HTMLElement, attributes };
}

describe('marquee', () => {
  it('refuses a text that has no column to scroll', () => {
    const { marquee } = createMarqueeClock();

    expect(() => marquee(aText(null).node, 'name')).toThrow('a marquee text needs the column it scrolls');
  });

  it.each([
    ['registers and marks a column its text overflows', 300, true],
    ['leaves a column its text fits unmarked and unregistered', 100, false],
  ])('measures on the next frame, and %s', (_case, scrollWidth, overflows) => {
    const { marquee } = createMarqueeClock();
    const { node, attributes } = aText(new ColumnMock(scrollWidth, 100));

    marquee(node, 'name');
    expect(attributes.has('data-marquee'), 'nothing is marked before the frame').toBe(false);
    frames.runOneFrame();

    expect(attributes.has('data-marquee'), 'the text is marked only if it overflows').toBe(overflows);
    expect(frames.queued.size, 'and a loop is in flight only for a marked column').toBe(overflows ? 1 : 0);
  });

  it('re-measures when the text changes, unmarking a column the new text fits', () => {
    const { marquee } = createMarqueeClock();
    const column = new ColumnMock(300, 100);
    const { node, attributes } = aText(column);
    const scroll = marquee(node, 'long name');
    frames.runOneFrame();
    expect(attributes.has('data-marquee'), 'the long text is marked').toBe(true);

    column.scrollWidth = 100;
    scroll.update('short');
    frames.runOneFrame();
    frames.runOneFrame();

    expect(attributes.has('data-marquee'), 'the short text is unmarked').toBe(false);
    expect(frames.cancelled.length, 'and the loop of the only column is cancelled').toBe(1);
  });

  // A browser asks for a font only once text in it is laid out, so until something is measured the fonts read as ready.
  it('measures again when the font its own first measurement asked for arrives', async () => {
    const font = Promise.withResolvers<undefined>();
    const fonts = { ready: Promise.resolve(undefined) };
    vi.stubGlobal('document', { fonts });
    let fontIn = false;
    const column = new ColumnMock(100, 100);
    Object.defineProperty(column, 'scrollWidth', {
      get: () => {
        fonts.ready = font.promise;
        return fontIn ? 300 : 100;
      },
    });
    const { node, attributes } = aText(column);
    createMarqueeClock().marquee(node, 'name');
    await Promise.resolve();
    while (frames.queued.size > 0) frames.runOneFrame();
    expect(attributes.has('data-marquee'), 'the text fits in the fallback face').toBe(false);

    fontIn = true;
    font.resolve(undefined);
    await font.promise;
    expect(frames.queued.size, 'a second measurement is due').toBe(1);
    frames.runOneFrame();

    expect(attributes.has('data-marquee'), 'the text overflows in its own font, so it is marked').toBe(true);
  });

  it('puts its column back home and stops its loop on destroy', () => {
    const { marquee } = createMarqueeClock();
    const column = new ColumnMock(300, 100);
    const scroll = marquee(aText(column).node, 'name');
    frames.runOneFrame();
    column.scrollLeft = 40;

    scroll.destroy();

    expect(column.scrollLeft, 'the column is home').toBe(0);
    expect(frames.queued.size, 'and no frame is left in flight').toBe(0);
  });
});
