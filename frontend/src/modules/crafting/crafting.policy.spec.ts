import type { CraftingPayload } from '../../lib/boundary/client';
import { expect, render, serveModuleData, test } from '../../../tests/render/harness';

/** A 1×1 PNG, the bytes the card answer carries. */
const PHOTO =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';

test('TST113: displays a photo the card answer carried under the shipped policy', async ({ page }) => {
  await serveModuleData(page, () => ({
    status: 200,
    data: {
      title: 'Cabled hat',
      mediaType: 'image/jpeg',
      photo: PHOTO,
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
