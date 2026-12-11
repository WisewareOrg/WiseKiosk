import {
  advanceHostClock,
  expect,
  holdHostClock,
  render,
  takeChurnRecord,
  test,
  tokenPx,
  type Fixture,
} from '../../../tests/render/harness';

/** The shared card against itself: its frame, its optional header band, its status state and the
    spacing between its children, with fixture content and no module's data. */

const CARD = '[data-card]';
const HEADER = '[data-card-header]';
const LINE = '[data-host-line]';
const HOST_STATUS = '[data-host-status]';
const HOST_REFERENCE = '[data-host-reference]';
const STATUS = '[data-card-status]';
const LABEL = '[data-card-status-label]';
const ICON = '[data-host-icon]';
const FOOTER = '[data-host-footer]';
const BODY_LINE = `${HOST_STATUS} [data-host-line]`;

function cardWith(header: boolean, footer = false): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-card', options: { header, footer } }] };
}

function statusCard(options: { icon?: boolean; override?: boolean; footer?: boolean } = {}): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-card', options: { status: true, ...options } }] };
}

test('draws the frame and the header band at the values the shared card is ruled to have', async ({ page }) => {
  await render(page, cardWith(true, true));
  const [xs, sm, md, stroke] = await Promise.all([
    tokenPx(page, '--space-xs'),
    tokenPx(page, '--space-sm'),
    tokenPx(page, '--space-md'),
    tokenPx(page, '--divider-stroke-width'),
  ]);

  const card = page.locator(CARD);
  await expect(card).toHaveCount(1);
  const frame = await card.evaluate((el) => {
    const style = getComputedStyle(el);
    return {
      boxSizing: style.boxSizing,
      paddingTop: parseFloat(style.paddingTop),
      paddingBottom: parseFloat(style.paddingBottom),
      paddingLeft: parseFloat(style.paddingLeft),
      paddingRight: parseFloat(style.paddingRight),
      borders: [style.borderTopWidth, style.borderRightWidth, style.borderBottomWidth, style.borderLeftWidth].map(
        parseFloat,
      ),
      radii: [
        style.borderTopLeftRadius,
        style.borderTopRightRadius,
        style.borderBottomRightRadius,
        style.borderBottomLeftRadius,
      ].map(parseFloat),
    };
  });

  const band = await page.locator(HEADER).evaluate((el) => {
    const style = getComputedStyle(el);
    return {
      columnGap: parseFloat(style.columnGap),
      paddingBottom: parseFloat(style.paddingBottom),
      dividerWidth: parseFloat(style.borderBottomWidth),
      dividerStyle: style.borderBottomStyle,
      margins: [style.marginTop, style.marginRight, style.marginBottom, style.marginLeft].map(parseFloat),
    };
  });

  const gaps = await card.evaluate((el) => {
    const boxes = [...el.querySelectorAll('[data-card-header], [data-card-body] > *, [data-host-footer]')].map((child) =>
      child.getBoundingClientRect(),
    );
    return boxes.slice(1).map((box, index) => box.top - boxes[index].bottom);
  });

  expect(frame.boxSizing, 'content-box, the ruled value').toBe('content-box');
  expect([frame.paddingTop, frame.paddingBottom], 'padding above and below is sm').toEqual([
    expect.closeTo(sm, 0),
    expect.closeTo(sm, 0),
  ]);
  expect([frame.paddingLeft, frame.paddingRight], 'padding to either side is md').toEqual([
    expect.closeTo(md, 0),
    expect.closeTo(md, 0),
  ]);
  expect(frame.borders, 'the border is twice the divider stroke on every side').toEqual(
    Array(4).fill(expect.closeTo(2 * stroke, 0)),
  );
  expect(frame.radii, 'the corners are radius sm').toEqual(Array(4).fill(expect.closeTo(sm, 0)));

  expect(band.columnGap, 'the band’s items are one sm apart').toBeCloseTo(sm, 0);
  expect(band.paddingBottom, 'the band’s padding below is xs').toBeCloseTo(xs, 0);
  expect(band.dividerWidth, 'the band’s divider is one divider stroke').toBeCloseTo(stroke, 0);
  expect(band.dividerStyle, 'and it is drawn').not.toBe('none');
  expect(band.margins, 'the band has no margin').toEqual([0, 0, 0, 0]);

  expect(gaps, 'the band, the three lines and the footer are stacked, each one sm from the last').toEqual(
    Array(4).fill(expect.closeTo(sm, 0)),
  );
});

test('draws no header band without a header, the body starting at the frame inset', async ({ page }) => {
  await render(page, cardWith(false));
  const [sm, stroke] = await Promise.all([tokenPx(page, '--space-sm'), tokenPx(page, '--divider-stroke-width')]);

  await expect(page.locator(CARD)).toHaveCount(1);
  await expect(page.locator(HEADER), 'no band is drawn').toHaveCount(0);
  await expect(page.locator(LINE), 'the body is still drawn').toHaveCount(3);
  await expect(page.locator(STATUS), 'no status is drawn without one').toHaveCount(0);
  await expect(page.locator(LINE).first(), 'and the lines are visible').toBeVisible();

  const inset = await page.locator(CARD).evaluate((el) => {
    const first = el.children[0].getBoundingClientRect();
    return first.top - el.getBoundingClientRect().top;
  });
  expect(inset, 'the first line sits at the border and the top padding, with nothing above it').toBeCloseTo(
    2 * stroke + sm,
    0,
  );
});

test('draws its icon and status as one group centred on the card', async ({ page }) => {
  await render(page, statusCard({ icon: true }));

  const status = page.locator(STATUS);
  await expect(status.locator(ICON), 'the icon is drawn inside the status').toBeVisible();
  await expect(status.locator(LABEL), 'and so is the label').toHaveText('Shut for the night');

  const offsets = await status.evaluate(
    (el, [labelSelector, iconSelector]) => {
      const box = el.getBoundingClientRect();
      const label = el.querySelector(labelSelector)!.getBoundingClientRect();
      const icon = el.querySelector(iconSelector)!.getBoundingClientRect();
      return {
        iconX: icon.left + icon.width / 2 - (box.left + box.width / 2),
        labelX: label.left + label.width / 2 - (box.left + box.width / 2),
        groupY: (icon.top + label.bottom) / 2 - (box.top + box.height / 2),
        iconAboveLabel: icon.bottom <= label.top + 1,
      };
    },
    [LABEL, ICON],
  );
  expect(Math.abs(offsets.iconX), 'the icon is on the horizontal middle').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.labelX), 'so is the label').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.groupY), 'the two together sit on the vertical middle').toBeLessThanOrEqual(1.5);
  expect(offsets.iconAboveLabel, 'the icon sits above the label').toBe(true);
});

test('hides its body while keeping the room it takes', async ({ page }) => {
  await render(page, statusCard());

  await expect(page.locator(BODY_LINE)).toHaveCount(3);
  const visibilities = await page.locator(BODY_LINE).evaluateAll((lines) =>
    lines.map((line) => getComputedStyle(line).visibility),
  );
  expect(visibilities, 'every body line is hidden').toEqual(['hidden', 'hidden', 'hidden']);
  await expect(page.locator(STATUS).locator(LABEL), 'the label is not').toBeVisible();
});

for (const [name, override] of [
  ['at the default gap', false],
  ['at a gap the consumer overrides', true],
] as const) {
  test(`stands exactly as tall as a card holding the same content live, ${name}`, async ({ page }) => {
    await render(page, statusCard({ override }));

    const reference = await page.locator(`${HOST_REFERENCE} [data-card]`).boundingBox();
    const withStatus = await page.locator(`${HOST_STATUS} [data-card]`).boundingBox();
    if (reference === null || withStatus === null) throw new Error('a card is not laid out');
    expect(
      Math.abs(withStatus.height - reference.height),
      'the status card keeps the reference card’s height, the body reading the card’s own gap',
    ).toBeLessThan(1);
  });
}

test('stands as tall with a footer under its status as a live card with the same footer', async ({ page }) => {
  await render(page, statusCard({ footer: true }));
  await expect(page.locator(`${HOST_REFERENCE} ${FOOTER}`), 'the live card draws its footer').toBeVisible();
  await expect(page.locator(`${HOST_STATUS} ${FOOTER}`), 'so does the status card').toBeVisible();

  const reference = await page.locator(`${HOST_REFERENCE} [data-card]`).boundingBox();
  const withStatus = await page.locator(`${HOST_STATUS} [data-card]`).boundingBox();
  if (reference === null || withStatus === null) throw new Error('a card is not laid out');
  expect(
    Math.abs(withStatus.height - reference.height),
    'the footer is outside what the status hides, so both cards are one height',
  ).toBeLessThan(1);
});

test('draws its footer, visible and exposed, under a status', async ({ page }) => {
  await render(page, statusCard({ footer: true }));

  const footer = page.locator(`${HOST_STATUS} ${FOOTER}`);
  await expect(footer, 'the footer is drawn').toHaveCount(1);
  await expect(footer, 'and visible').toBeVisible();
  const state = await footer.evaluate((el) => {
    const card = el.closest('[data-card]') as Element;
    const hidden = (node: Element | null): boolean => {
      for (let at = node; at !== null && at !== card.parentElement; at = at.parentElement) {
        if (at.getAttribute('aria-hidden') === 'true' || getComputedStyle(at).visibility === 'hidden') return true;
      }
      return false;
    };
    return {
      hidden: hidden(el),
      inStatus: el.closest('[data-card-status]') !== null,
      lastInCard: [...card.children].at(-1)?.contains(el) === true,
    };
  });
  expect(state.hidden, 'nothing at or above the footer is aria-hidden or visibility hidden').toBe(false);
  expect(state.inStatus, 'the footer is not part of the status').toBe(false);
  expect(state.lastInCard, 'the footer is the last thing in the card').toBe(true);
});

test('draws the same elements as its status comes and goes', async ({ page }) => {
  await holdHostClock(page, new Date('2026-08-30T12:00:00Z'));
  await render(page, { modules: [{ region: 'middle_center', module: 'lib-card', options: { toggle: true } }] });
  await expect(page.locator(STATUS), 'no status to begin with').toHaveCount(0);

  await advanceHostClock(page, 1000);
  await expect(page.locator(LABEL), 'the status comes').toHaveText('Shut for the night');
  expect(await takeChurnRecord(page), 'showing a status adds and removes no element').toEqual([]);

  await advanceHostClock(page, 1000);
  await expect(page.locator(STATUS), 'the status goes').toHaveCount(0);
  expect(await takeChurnRecord(page), 'clearing a status adds and removes no element').toEqual([]);
  await expect(page.locator(FOOTER), 'the footer is there throughout').toBeVisible();
});

test('shrinks to a height smaller than its content, its body taking the difference', async ({ page }) => {
  await render(page, { modules: [{ region: 'middle_center', module: 'lib-card', options: { fill: true } }] });

  const sizes = await page.locator(CARD).evaluate((card) => {
    const height = (selector: string) => card.querySelector(selector)?.getBoundingClientRect().height ?? NaN;
    return {
      host: (card.parentElement as Element).getBoundingClientRect().height,
      card: card.getBoundingClientRect().height,
      body: height('[data-card-body]'),
      lines: [...card.querySelectorAll('[data-host-line]')].reduce(
        (sum, line) => sum + line.getBoundingClientRect().height,
        0,
      ),
    };
  });
  expect(sizes.card, 'the card is no taller than the height it is given').toBeLessThanOrEqual(sizes.host + 1);
  expect(sizes.body, 'the body takes the shortfall, so it is shorter than its lines').toBeLessThan(sizes.lines);
  expect(sizes.body, 'and still drawn').toBeGreaterThan(0);
});
