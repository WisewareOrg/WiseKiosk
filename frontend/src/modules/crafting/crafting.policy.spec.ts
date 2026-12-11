import { expect, render, serveModuleData, test } from '../../../tests/render/harness';

/**
 * TST113. Runs in the policy project, which serves the page under the headers it ships with, and
 * also in the ordinary one, where it proves the photo decodes without them. The harness's own
 * violation check stops once `render` settles and the photo arrives with the module's read, so this
 * reads the page's console itself until the photo has drawn.
 */

/** A real, decodable 1 x 1 PNG, carried as the reply carries every photo. */
const PHOTO =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==';

test('TST113: a photo carried in the reply decodes and displays on the served page under its shipped policy', async ({
  page,
}) => {
  const violations: string[] = [];
  page.on('console', (message) => {
    if (/Content Security Policy/.test(message.text())) violations.push(message.text());
  });
  await serveModuleData(page, () => ({
    status: 200,
    data: { entries: [{ available: true, title: 'Quilted Table Runner', photo: PHOTO }] },
  }));
  await render(page, { modules: [{ region: 'top_center', module: 'crafting' }] });

  const photo = page.locator('[data-card] img');
  await expect(photo).toHaveAttribute('src', PHOTO);
  await expect
    .poll(() => photo.evaluate((image) => (image as HTMLImageElement).naturalWidth), 'the photo decodes')
    .toBeGreaterThan(0);
  expect(violations, 'and the policy refused nothing while it did').toEqual([]);
});
