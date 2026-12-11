import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { expect, render, test, watchPolicyViolations } from '../harness';

/**
 * The render-policy gate's own self-test for images: under the shipped policy a `data:` image
 * raises no violation, and an image from another origin raises one that `render` throws for. The
 * second case asserts that rejection by its reason, which is how the gate is shown able to fail
 * without a seeded defect: were the policy to admit the address, `render` would return and the case
 * would fail.
 */

/** The bytes the exemption fixture has always carried, as the `data:` URI that fixture once was. */
const DATA_IMAGE = `data:image/gif;base64,${readFileSync(
  fileURLToPath(new URL('../stubs/bright-image.gif', import.meta.url)),
).toString('base64')}`;

/** An address on another origin: refused by the policy before any request, and never resolvable. */
const CROSS_ORIGIN_IMAGE = 'https://image-host.invalid/photo.png';

/** What `render` throws for a policy violation; the harness's own pattern is private. */
const POLICY_VIOLATION = /Content Security Policy/;

async function renderImage(page: Page, src: string): Promise<string[]> {
  const violations = watchPolicyViolations(page);
  await render(page, { modules: [{ region: 'middle_center', module: 'image-source', options: { src } }] });
  return violations;
}

test('a data: image is admitted by the policy the page ships with', async ({ page }) => {
  const violations = await renderImage(page, DATA_IMAGE);

  await expect
    .poll(() => page.locator('[data-stub="image-source"] img').evaluate((image) => (image as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);
  expect(violations, JSON.stringify(violations, null, 2)).toEqual([]);
});

test('a cross-origin https image is refused by the policy, and the gate reports it', async ({ page }) => {
  await expect(renderImage(page, CROSS_ORIGIN_IMAGE)).rejects.toThrow(POLICY_VIOLATION);
});
