import { expect, render, serveModuleData, test } from '../../../tests/render/harness';

/** A 1×1 PNG, carried in the reply the way the route carries a photograph. */
const PHOTO =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';

test('TST113: displays a photo its reply carried under the shipped policy', async ({ page }) => {
  await serveModuleData(page, () => ({
    status: 200,
    data: { entries: [{ available: true, title: 'Cabled hat', photo: PHOTO }] },
  }));
  await render(page, { modules: [{ region: 'middle_center', module: 'crafting' }] });

  const photo = page.locator('[data-crafting-photo]');
  await expect(photo).toHaveAttribute('src', PHOTO);
  await expect
    .poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth), {
      message: 'the photo decodes: its natural width is above zero',
    })
    .toBeGreaterThan(0);
});
