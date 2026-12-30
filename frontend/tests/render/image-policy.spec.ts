import { readFileSync } from 'node:fs';

import { expect, render, test } from './harness';

/**
 * An image a module makes from its payload's bytes, drawn from a `blob:` URL, against the policy the
 * page ships with (playwright.policy.config.ts).
 */
const GIF = readFileSync(new URL('./mocks/bright-image.gif', import.meta.url)).toString('base64');

test('displays an image drawn from a blob: URL under the shipped policy', async ({ page }) => {
  await render(page, { modules: [{ region: 'middle_center', module: 'fits' }] });

  const naturalWidth = await page.evaluate(async (gif) => {
    const image = document.createElement('img');
    image.src = URL.createObjectURL(
      new Blob([Uint8Array.from(atob(gif), (c) => c.charCodeAt(0))], { type: 'image/gif' }),
    );
    document.body.append(image);
    await image.decode();
    return image.naturalWidth;
  }, GIF);

  expect(naturalWidth, 'the image decodes and is displayed').toBeGreaterThan(0);
});
