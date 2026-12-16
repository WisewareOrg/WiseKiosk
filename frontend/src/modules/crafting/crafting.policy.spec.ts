import type { CraftingPayload } from '../../lib/boundary/client';
import { expect, render, serveModuleData, test } from '../../../tests/render/harness';

/** A 1×1 PNG, the bytes the photo route answers with. */
const PHOTO = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
  'base64',
);

test('TST113: displays a photo its own route answered under the shipped policy', async ({ page }) => {
  await serveModuleData(page, () => ({
    status: 200,
    data: {
      title: 'Cabled hat',
      mediaType: 'image/png',
      photo: PHOTO.toString('base64'),
    } satisfies CraftingPayload,
  }));
  await render(page, { modules: [{ region: 'middle_center', module: 'crafting' }] });

  const photo = page.locator('[data-crafting-photo]');
  await expect(photo).toHaveAttribute('src', /^blob:/);
  await expect
    .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth), {
      message: 'the photo decodes: its natural width is above zero',
    })
    .toBeGreaterThan(0);
});
