import type { Page } from '@playwright/test';

import { holdHostClock, render, type Fixture } from './harness';

/** The module a rig function addresses: its root and its title carry `data-<module>` attributes. */
export type Surface = { module: string };

/** The host time the rotation specs hold the clock at. */
export const HOST_TIME = new Date('2026-08-31T14:00:00Z');

/** The pixel a photo's bytes carry, told apart by position. */
export function pixelAt(position: number): [number, number, number] {
  return [(position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256];
}

/** A 1×1 BMP whose one pixel is `pixelAt(position)`: the page types it by the card's media type, and the browser decodes it by its bytes. */
export function bmpAt(position: number): Buffer {
  const [red, green, blue] = pixelAt(position);
  const file = Buffer.alloc(58);
  file.write('BM');
  [[2, 58], [10, 54], [14, 40], [18, 1], [22, 1]].forEach(([at, value]) => file.writeUInt32LE(value, at));
  [[26, 1], [28, 24]].forEach(([at, value]) => file.writeUInt16LE(value, at));
  file.set([blue, green, red], 54);
  return file;
}

/** The fixture placing the module in a region with its options. */
export function placed(surface: Surface, options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: surface.module, options }] };
}

/** The replies a spec holds back: `hold(at)` holds the next reply to place `at` until the returned release is called, and `wait(at)` is what the route awaits before it answers. */
export function heldReplies() {
  const held = new Map<number, Promise<void>>();
  return {
    hold(at: number) {
      let release!: () => void;
      held.set(at, new Promise<void>((resolve) => (release = resolve)));
      return release;
    },
    async wait(at: number) {
      const waiting = held.get(at);
      held.delete(at);
      await waiting;
    },
  };
}

/** Holds the host clock, stages the module's route, renders the module and awaits its first title. */
export async function rotating<Rotation extends { options: Record<string, unknown> }>(
  page: Page,
  surface: Surface,
  stage: () => Promise<Rotation>,
): Promise<Rotation> {
  await holdHostClock(page, HOST_TIME);
  const rotation = await stage();
  await render(page, placed(surface, rotation.options));
  await page.locator(`[data-${surface.module}] [data-${surface.module}-title]`).first().waitFor({ state: 'attached' });
  return rotation;
}

/**
 * The one pixel the module's photo draws, or null where it has no source. A landed read replaces the
 * photo's object URL and revokes the old one, so a decode of a source that changed is repeated, at
 * most three times in all.
 */
export async function pixelShown(page: Page, surface: Surface): Promise<number[] | null> {
  return page.evaluate(async (module) => {
    const photo = document.querySelector(`[data-${module}] [data-${module}-photo]`);
    if (!(photo instanceof HTMLImageElement) || !photo.getAttribute('src')) return null;
    for (let decodes = 0; decodes < 3; decodes += 1) {
      const source = photo.getAttribute('src');
      const failure = await photo.decode().then(
        () => null,
        (error: unknown) => error,
      );
      if (photo.getAttribute('src') !== source) continue;
      if (failure) throw failure;
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = 1;
      const context = canvas.getContext('2d')!;
      context.drawImage(photo, 0, 0, 1, 1);
      return [...context.getImageData(0, 0, 1, 1).data.slice(0, 3)];
    }
    throw new Error('the photo’s source changed on each of 3 decodes');
  }, surface.module);
}
