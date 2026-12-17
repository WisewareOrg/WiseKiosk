import { expect, render, serveModuleData, test } from '../../../tests/render/harness';

/** A 1×1 PNG, the bytes the photo route answers with. */
const PHOTO = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
  'base64',
);

test('TST113: displays a photo its own route answered under the shipped policy', async ({ page }) => {
  await page.route('**/api/crafting/photo', (route) =>
    route.fulfill({ status: 200, contentType: 'image/png', body: PHOTO }),
  );
  await serveModuleData(page, () => ({
    status: 200,
    data: { entries: [{ available: true, craft: 'knitting', title: 'Cabled hat', photo: '/photo-0.png' }] },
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
