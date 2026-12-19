import type { CampingPayload } from '../../lib/boundary/client';
import { advanceHostClock, expect, holdHostClock, render, serveModuleData, test } from '../../../tests/render/harness';

/** A 1×1 PNG, the bytes each photo of the answer carries. */
const PHOTO =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';

/** A rotation interval over the two photos: each is held for half of it. */
const INTERVAL_S = 20;

test('TST142: displays each photo the answer carried under the shipped policy', async ({ page }) => {
  await holdHostClock(page, new Date('2026-08-31T14:00:00Z'));
  await serveModuleData(page, () => ({
    status: 200,
    data: {
      name: 'Split Mountain Group Campground',
      park: 'Dinosaur National Monument',
      state: 'UT',
      parkDescription: 'A park of canyons.',
      description: 'A campground by the river.',
      mediaType: 'image/jpeg',
      photos: [PHOTO, PHOTO],
    } satisfies CampingPayload,
  }));
  await render(page, { modules: [{ region: 'middle_center', module: 'camping', options: { count: 1, photos_per_campground: 2, rotation_interval_seconds: INTERVAL_S } }] });

  const photo = page.locator('[data-camping-photo]');
  const shown: string[] = [];
  for (const [step, at] of [0, 1].entries()) {
    if (step > 0) await advanceHostClock(page, (INTERVAL_S * 1000) / 2);
    await expect(photo, `photo ${at + 1} is drawn from a blob`).toHaveAttribute('src', /^blob:/);
    await expect
      .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth), {
        message: `photo ${at + 1} decodes: its natural width is above zero`,
      })
      .toBeGreaterThan(0);
    shown.push((await photo.getAttribute('src'))!);
  }

  expect(new Set(shown).size, 'the two photos shown are the two the answer carried').toBe(2);
});
