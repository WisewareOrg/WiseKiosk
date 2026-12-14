import { describe, expect, it } from 'vitest';

import { validateConfiguration } from './validate';

describe('the configuration validator', () => {
  it('accepts a configuration that names modules and a band depth', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'top_bar', module: 'clock' },
        { region: 'middle_center', module: 'weather', options: { location: { lat: 42.36, lon: -71.06 } } },
      ],
      edge_band: 3,
    });

    expect(result.valid).toBe(true);
  });

  it('accepts a configuration declaring no band depth', () => {
    expect(validateConfiguration({ modules: [] }).valid).toBe(true);
  });

  it('reports every fault in one pass rather than stopping at the first', () => {
    const result = validateConfiguration({
      colour: 'red',
      modules: [{ region: 'middle', spin: true }],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toHaveLength(4);
    expect(result.faults.map((fault) => fault.where)).toEqual([
      '',
      '/modules/0',
      '/modules/0',
      '/modules/0/region',
    ]);
  });

  it('names the unknown key an operator has to find', () => {
    const result = validateConfiguration({ modules: [], nonsense: 1 });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults[0].what).toContain('nonsense');
  });

  it('lists the regions on offer when one is not in the roster', () => {
    const result = validateConfiguration({ modules: [{ region: 'centre', module: 'clock' }] });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults[0].what).toContain('top_bar');
    expect(result.faults[0].what).toContain('bottom_bar');
  });

  // The clock's section is a per-module one: its keys are asked only of a placement that names the
  // clock. Both directions are driven below: a section nothing narrows would admit a typo
  // on a clock placement, and a section applied to every placement would reject the keys of a module
  // it was never written for.
  it('accepts the keys the clock offers, at values that are not their defaults', () => {
    const result = validateConfiguration({
      modules: [
        {
          region: 'top_bar',
          module: 'clock',
          options: { twenty_four_hour: false, show_seconds: false, show_date: false },
        },
      ],
    });

    expect(result.valid).toBe(true);
  });

  it('names the key an operator misspelled in a clock placement', () => {
    const result = validateConfiguration({
      modules: [{ region: 'top_bar', module: 'clock', options: { twelve_hour: true } }],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults.map((fault) => fault.what).join(' ')).toContain('twelve_hour');
  });

  it('rejects a clock option carrying the wrong kind of value', () => {
    const result = validateConfiguration({
      modules: [{ region: 'top_bar', module: 'clock', options: { show_date: 'yes' } }],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    // The fault is read rather than the verdict: a schema that rejected every configuration would
    // satisfy the verdict alone, and would not name the key or say what was wrong with it.
    expect(result.faults).toContainEqual({ where: '/modules/0/options/show_date', what: 'must be boolean' });
  });

  // The discriminating case for the scoping, and the one that says which direction it runs in: the
  // same key set that is a typo on a clock placement is not a typo on a module the schema declares
  // no section for, so it is admitted there. A schema applying the clock's section to every
  // placement rejects this, which is what makes the case worth driving.
  //
  // The module named has to be one the schema declares nothing about, so it moves as sections are
  // added.
  it('does not judge a module with no section of its own by the clock’s keys', () => {
    const result = validateConfiguration({
      modules: [{ region: 'top_bar', module: 'compliments', options: { greeting: 'hello' } }],
    });

    expect(result.valid).toBe(true);
  });

  // The weather module's section, driven the same four ways the clock's is, plus the one thing that
  // tells the two sections apart: the clock's keys are all omissible and weather's location is not,
  // there being no point on the earth's surface that would do in the absence of a named one.
  it('accepts the keys the weather module offers', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'weather', options: { location: { lat: 42.36, lon: -71.06 } } },
      ],
    });

    expect(result.valid).toBe(true);
  });

  it('names the key an operator misspelled in a weather placement', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'weather', options: { location: { lat: 42.36, long: -71.06 } } },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults.map((fault) => fault.what).join(' ')).toContain('long');
  });

  it('rejects a weather location carrying the wrong kind of value', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'weather', options: { location: { lat: 'north', lon: -71.06 } } },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    // The fault rather than the verdict, for the reason the clock's own wrong-type case gives: a
    // schema rejecting every configuration satisfies the verdict and names nothing.
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/location/lat',
      what: 'must be number',
    });
  });

  // Both spellings of leaving it out, because the two are caught by different halves of the schema
  // and each half passes the other's case. A placement carrying an empty options object is refused
  // by the section's own `required`; a placement carrying no options key at all never reaches the
  // section, so it is refused by the `then` branch instead. Written with only one of the two, a
  // weather placement missing its location validates clean and the component reads `lat` off
  // nothing.
  it('names what a weather placement left out rather than admitting it', () => {
    const withEmptyOptions = validateConfiguration({
      modules: [{ region: 'middle_center', module: 'weather', options: {} }],
    });

    expect(withEmptyOptions.valid).toBe(false);
    if (withEmptyOptions.valid) {
      return;
    }
    expect(withEmptyOptions.faults.map((fault) => fault.what).join(' ')).toContain('location');

    const withNoOptions = validateConfiguration({
      modules: [{ region: 'middle_center', module: 'weather' }],
    });

    expect(withNoOptions.valid).toBe(false);
    if (withNoOptions.valid) {
      return;
    }
    expect(withNoOptions.faults.map((fault) => fault.what).join(' ')).toContain('options');
  });

  it('does not judge a clock placement by the weather module’s keys', () => {
    const result = validateConfiguration({
      modules: [{ region: 'top_bar', module: 'clock', options: { show_date: true } }],
    });

    // The scoping's other direction, and the one the second section made assertable: weather's
    // location is required, so a schema asking every placement for it rejects this clock.
    expect(result.valid).toBe(true);
  });

  // The park-wait-times module's blacklist keys (#309): the toggle for its own prebuilt
  // exclusion list and the operator's own list of ride names to exclude besides it, each omissible
  // and each taking a default the schema states rather than the placement — driven the same four
  // ways the clock's and weather's own keys are above.
  it('accepts the blacklist keys the park-wait-times module offers, at values that are not their defaults', () => {
    const result = validateConfiguration({
      modules: [
        {
          region: 'middle_center',
          module: 'park_wait_times',
          options: {
            parks: ['Magic Kingdom'],
            columns: 1,
            rows: 1,
            use_default_blacklist: false,
            blacklist: ['Cinderella Castle'],
          },
        },
      ],
    });

    expect(result.valid).toBe(true);
  });

  it('rejects a park-wait-times blacklist toggle carrying the wrong kind of value', () => {
    const result = validateConfiguration({
      modules: [
        {
          region: 'middle_center',
          module: 'park_wait_times',
          options: { parks: ['Magic Kingdom'], columns: 1, rows: 1, use_default_blacklist: 'yes' },
        },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    // The fault is read rather than the verdict, for the reason the clock's and weather's own
    // wrong-type cases give above: a schema that rejected every configuration would satisfy the
    // verdict alone, and would not name the key or say what was wrong with it.
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/use_default_blacklist',
      what: 'must be boolean',
    });
  });

  it('rejects a park-wait-times blacklist carrying the wrong kind of value', () => {
    const result = validateConfiguration({
      modules: [
        {
          region: 'middle_center',
          module: 'park_wait_times',
          options: { parks: ['Magic Kingdom'], columns: 1, rows: 1, blacklist: 'Cinderella Castle' },
        },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/blacklist',
      what: 'must be array',
    });
  });

  // The park-wait-times module's own required keys: which parks are shown
  // and how the grid is shaped carry no default, the same way weather's location does not above.
  it('names the missing key when a park-wait-times placement omits its own parks list', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'park_wait_times', options: { columns: 1, rows: 1 } },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({
      where: '/modules/0/options',
      what: "must have required property 'parks': parks",
    });
  });

  it('rejects a park-wait-times parks list left empty', () => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'park_wait_times', options: { parks: [], columns: 1, rows: 1 } },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/parks',
      what: 'must NOT have fewer than 1 items',
    });
  });

  it('rejects a park-wait-times grid shaped with fewer than one column or row', () => {
    const zeroColumns = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'park_wait_times', options: { parks: ['Epcot'], columns: 0, rows: 1 } },
      ],
    });
    expect(zeroColumns.valid).toBe(false);
    if (zeroColumns.valid) {
      return;
    }
    expect(zeroColumns.faults).toContainEqual({ where: '/modules/0/options/columns', what: 'must be >= 1' });

    const zeroRows = validateConfiguration({
      modules: [
        { region: 'middle_center', module: 'park_wait_times', options: { parks: ['Epcot'], columns: 1, rows: 0 } },
      ],
    });
    expect(zeroRows.valid).toBe(false);
    if (zeroRows.valid) {
      return;
    }
    expect(zeroRows.faults).toContainEqual({ where: '/modules/0/options/rows', what: 'must be >= 1' });
  });

  it('rejects a park-wait-times rotation interval below the eight-second floor', () => {
    const result = validateConfiguration({
      modules: [
        {
          region: 'middle_center',
          module: 'park_wait_times',
          options: { parks: ['Epcot'], columns: 1, rows: 1, rotation_interval_seconds: 1 },
        },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/rotation_interval_seconds',
      what: 'must be >= 8',
    });
  });

  it('rejects a document that is not an object at all', () => {
    const result = validateConfiguration([]);

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).not.toHaveLength(0);
  });
});

// The crafting module's section. The bounds are SRS074<!-- The crafting module admits per craft a daily count of 1 to 16, a recent window of 1 to 50 no smaller than the count, and a slot within the count -->'s literals, stated again here rather than
// derived from the backend's (TST095<!-- The configuration refuses a craft's count and window just past their bounds, as the backend does -->: each side holds the same literals).
describe('the crafting section of the configuration validator', () => {
  const crafting = (options?: unknown) => ({
    modules: [{ region: 'middle_center', module: 'crafting', ...(options === undefined ? {} : { options }) }],
  });
  // Spelled here on purpose, not read from schema.json: a schema default that drifts fails the defaults test.
  const FEED_DEFAULTS = { per_day: 4, from_newest: 30 };

  // The expected pair is the whole feed as the validator leaves it, so a row also fails on a
  // schema that admits the value but never fills the omitted half.
  it.each([
    { given: { per_day: 1 }, filled: { per_day: 1, from_newest: 30 } },
    { given: { per_day: 16 }, filled: { per_day: 16, from_newest: 30 } },
    { given: { from_newest: 1, per_day: 1 }, filled: { per_day: 1, from_newest: 1 } },
    { given: { per_day: 16, from_newest: 50 }, filled: { per_day: 16, from_newest: 50 } },
    { given: { per_day: 5, from_newest: 5 }, filled: { per_day: 5, from_newest: 5 } },
    { given: { from_newest: 4 }, filled: { per_day: 4, from_newest: 4 } },
  ])('TST095: admits a feed asking $given and leaves it as $filled', ({ given, filled }) => {
    const result = validateConfiguration(crafting({ knitting: given }));

    expect(result.valid).toBe(true);
    if (!result.valid) {
      return;
    }
    expect(result.configuration.modules[0].options).toMatchObject({ knitting: filled });
  });

  it.each([
    { given: { per_day: 0 }, where: 'per_day', what: 'must be >= 1' },
    { given: { per_day: 17 }, where: 'per_day', what: 'must be <= 16' },
    { given: { per_day: 1, from_newest: 0 }, where: 'from_newest', what: 'must be >= 1' },
    { given: { per_day: 4, from_newest: 51 }, where: 'from_newest', what: 'must be <= 50' },
    { given: { per_day: 5, from_newest: 4 }, where: 'from_newest', what: 'must be >= 5' },
    // A window given alone is judged against the count the schema defaults to, which is the order
    // the allOf has to be written in.
    { given: { from_newest: 3 }, where: 'from_newest', what: 'must be >= 4' },
  ])('TST095: refuses a feed asking $given', ({ given, where, what }) => {
    const result = validateConfiguration(crafting({ sewing: given }));

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({ where: `/modules/0/options/sewing/${where}`, what });
  });

  it('rejects a crafting rotation interval below the eleven-second floor', () => {
    const result = validateConfiguration(crafting({ rotation_interval_seconds: 10 }));

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({ where: '/modules/0/options/rotation_interval_seconds', what: 'must be >= 11' });
  });

  it('refuses a key the feed does not offer, naming it', () => {
    const result = validateConfiguration(crafting({ quilting: { per_week: 2 } }));

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual(
      expect.objectContaining({ where: '/modules/0/options/quilting', what: expect.stringContaining('per_week') }),
    );
  });

  it('takes every default from the schema when the placement omits its options', () => {
    const result = validateConfiguration(crafting());

    expect(result.valid).toBe(true);
    if (!result.valid) {
      return;
    }
    expect(result.configuration.modules[0].options).toEqual({
      rotation_interval_seconds: 11,
      knitting: FEED_DEFAULTS,
      sewing: FEED_DEFAULTS,
      quilting: FEED_DEFAULTS,
    });
  });
});
