/** px/s, shared by every row. */
export const MARQUEE_PX_PER_S = 30;

/** Seconds held at home before the scroll. */
export const HOLD_HOME_S = 2;

/** Seconds held at the end before returning home. */
export const HOLD_END_S = 2;

/** A marquee clock: its cycle, the columns on it, and the action that puts a text's column on it. */
export interface MarqueeClock {
  /** Restarts this clock's cycle at home. */
  start: () => void;
  /** Registers or re-measures a column; one joining mid-loop takes the cycle in flight. */
  register: (column: HTMLElement, distance: number) => void;
  unregister: (column: HTMLElement) => void;
  /**
   * Scrolls the overflowing text's parent column on this clock. The parameter is unread: `update`
   * re-measures, so a keyed-by-position `{#each}` can pass the text to re-measure after a re-sort.
   *
   * - Measures on the next frame, because the column's width can be set after the node mounts.
   * - Registers the column if it overflows and unregisters it otherwise.
   * - Sets `data-marquee` on the node when the column is registered and removes it otherwise.
   * - Re-measures on `update`.
   * - Unregisters on destroy; the column is captured at mount, so a detached column is safe.
   */
  marquee: (node: HTMLElement, text: string) => MarqueeScroll;
}

/** What `marquee` hands back: the re-measure for a changed text, and the release of the column. */
export interface MarqueeScroll {
  update: (text: string) => void;
  destroy: () => void;
}

/**
 * A marquee loop and cycle clock. A frame writes `scrollLeft` and reads no geometry; each column's
 * distance is cached at registration. State is per instance, so modules do not share a clock.
 */
export function createMarqueeClock(): MarqueeClock {
  /** Column → scroll distance (`scrollWidth - clientWidth`), measured at registration. */
  const columns = new Map<HTMLElement, number>();

  let frame: number | null = null;

  let cycleStartMs = 0;

  /** One frame: hold home, scroll at `MARQUEE_PX_PER_S`, hold at the end, then home until `start`. */
  function step(nowMs: number): void {
    // Floored at zero: a cycle reset timestamped inside an interval callback can sit later than the
    // frame timestamp of the frame already in flight, which would otherwise read as negative elapsed.
    const elapsed = Math.max(0, (nowMs - cycleStartMs) / 1000);
    for (const [column, distance] of columns) {
      const moveTime = distance / MARQUEE_PX_PER_S;
      column.scrollLeft =
        elapsed < HOLD_HOME_S || elapsed >= HOLD_HOME_S + moveTime + HOLD_END_S
          ? 0
          : Math.min((elapsed - HOLD_HOME_S) * MARQUEE_PX_PER_S, distance);
    }
    frame = requestAnimationFrame(step);
  }

  function start(): void {
    cycleStartMs = performance.now();
  }

  function register(column: HTMLElement, distance: number): void {
    columns.set(column, distance);
    if (frame !== null) return;
    // A loop starting from empty starts a cycle, not a stale one left by the last teardown.
    cycleStartMs = performance.now();
    frame = requestAnimationFrame(step);
  }

  function unregister(column: HTMLElement): void {
    if (!columns.delete(column)) return;
    column.scrollLeft = 0;
    if (columns.size === 0 && frame !== null) {
      cancelAnimationFrame(frame);
      frame = null;
    }
  }

  const marquee = (node: HTMLElement): MarqueeScroll => {
    // Captured now: `destroy` can run with the node already detached.
    const parent = node.parentElement;
    if (parent === null) throw new Error('a marquee text needs the column it scrolls');
    const column: HTMLElement = parent;

    let destroyed = false;

    // A measure still queued at teardown reads a detached column as zero and unregisters.
    function measure(first = false): void {
      requestAnimationFrame(() => {
        const distance = column.scrollWidth - column.clientWidth;
        // Read once the first measurement has laid the text out, which is what asks for the bundled
        // font; measured again when it arrives, since the text was measured in the fallback face.
        if (first) {
          void document.fonts.ready.then(() => {
            if (!destroyed) measure();
          });
        }
        if (distance <= 0) {
          unregister(column);
          node.removeAttribute('data-marquee');
          return;
        }
        register(column, distance);
        node.setAttribute('data-marquee', '');
      });
    }

    measure(true);
    return {
      update: () => {
        measure();
      },
      destroy() {
        destroyed = true;
        unregister(column);
      },
    };
  };

  return { start, register, unregister, marquee };
}
