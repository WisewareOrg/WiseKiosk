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

  // Each floor is spelled here on purpose, not read from schema.json, so a floor that drifts fails.
  it.each([
    { module: 'park_wait_times', options: { parks: ['Epcot'], columns: 1, rows: 1 }, floor: 8 },
    { module: 'crafting', options: {}, floor: 11 },
  ])('rejects a $module rotation interval one second below its $floor-second floor', ({ module, options, floor }) => {
    const result = validateConfiguration({
      modules: [
        { region: 'middle_center', module, options: { ...options, rotation_interval_seconds: floor - 1 } },
      ],
    });

    expect(result.valid).toBe(false);
    if (result.valid) {
      return;
    }
    expect(result.faults).toContainEqual({
      where: '/modules/0/options/rotation_interval_seconds',
      what: `must be >= ${floor}`,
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

// The crafting module's section. The bounds are SRS074<!-- The crafting module admits per craft a count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->'s literals, stated again here rather than
// derived from the backend's (TST095<!-- The configuration admits a craft's count and window at their bounds and refuses them just past -->: each side holds the same literals).
describe('the crafting section of the configuration validator', () => {
  const crafting = (options?: unknown) => ({
    modules: [{ region: 'middle_center', module: 'crafting', ...(options === undefined ? {} : { options }) }],
  });
  // Spelled here on purpose, not read from schema.json: a schema default that drifts fails the defaults test.
  const FEED_DEFAULTS = { count: 4, from_newest: 30 };

  // The expected pair is the whole feed as the validator leaves it, so a row also fails on a
  // schema that admits the value but never fills the omitted half.
  it.each([
    { given: { count: 1 }, filled: { count: 1, from_newest: 30 } },
    { given: { count: 16 }, filled: { count: 16, from_newest: 30 } },
    { given: { from_newest: 1, count: 1 }, filled: { count: 1, from_newest: 1 } },
    { given: { count: 16, from_newest: 50 }, filled: { count: 16, from_newest: 50 } },
    { given: { count: 5, from_newest: 5 }, filled: { count: 5, from_newest: 5 } },
    { given: { from_newest: 4 }, filled: { count: 4, from_newest: 4 } },
  ])('TST095: admits a feed asking $given and leaves it as $filled', ({ given, filled }) => {
    const result = validateConfiguration(crafting({ knitting: given }));

    expect(result.valid).toBe(true);
    if (!result.valid) {
      return;
    }
    expect(result.configuration.modules[0].options).toMatchObject({ knitting: filled });
  });

  it.each([
    { given: { count: 0 }, where: 'count', what: 'must be >= 1' },
    { given: { count: 17 }, where: 'count', what: 'must be <= 16' },
    { given: { count: 1, from_newest: 0 }, where: 'from_newest', what: 'must be >= 1' },
    { given: { count: 4, from_newest: 51 }, where: 'from_newest', what: 'must be <= 50' },
    { given: { count: 5, from_newest: 4 }, where: 'from_newest', what: 'must be >= 5' },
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

// The camping module's section. The bounds, floors and defaults are SRS092<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value -->'s
// literals, written out here rather than computed from the schema's own rungs, so a floor that drifts fails a row.
describe('the camping section of the configuration validator', () => {
  const camping = (options?: unknown, module = 'camping') => ({
    modules: [{ region: 'middle_center', module, ...(options === undefined ? {} : { options }) }],
  });
  const optionsOf = (options?: unknown) => {
    const result = validateConfiguration(camping(options));
    return result.valid ? { valid: true as const, options: result.configuration.modules[0].options } : { valid: false as const, faults: result.faults };
  };

  it.each([1, 8, 24])('TST123: admits a count of %s', (count) => {
    expect(optionsOf({ count })).toEqual({ valid: true, options: { count, photos_per_campground: 6, rotation_interval_seconds: 45 } });
  });

  it.each([0, 25, 2.5, '8', null])('TST123: refuses a count of %j', (count) => {
    const result = optionsOf({ count });

    expect(result.valid).toBe(false);
    expect(result.valid ? [] : result.faults).toContainEqual(expect.objectContaining({ where: '/modules/0/options/count' }));
  });

  it.each([
    { photos: 1, interval: 45 },
    { photos: 6, interval: 45 },
    { photos: 14, interval: 84 },
  ])('TST123: admits $photos photos a campground', ({ photos, interval }) => {
    expect(optionsOf({ photos_per_campground: photos })).toEqual({ valid: true, options: { count: 8, photos_per_campground: photos, rotation_interval_seconds: interval } });
  });

  it.each([0, 15, 2.5])('TST123: refuses %s photos a campground', (photos) => {
    const result = optionsOf({ photos_per_campground: photos });

    expect(result.valid).toBe(false);
    expect(result.valid ? [] : result.faults).toContainEqual(expect.objectContaining({ where: '/modules/0/options/photos_per_campground' }));
  });

  // The floor is the longer of 12.21 s and 6 s a photo, written out for each photo number.
  const FLOORS = [12.21, 12.21, 18, 24, 30, 36, 42, 48, 54, 60, 66, 72, 78, 84];

  it.each(FLOORS.map((floor, at) => ({ photos: at + 1, floor })))('TST123: at $photos photos admits an interval of $floor and refuses one 0.01 s less', ({ photos, floor }) => {
    const admitted = optionsOf({ photos_per_campground: photos, rotation_interval_seconds: floor });
    const refused = optionsOf({ photos_per_campground: photos, rotation_interval_seconds: Number((floor - 0.01).toFixed(2)) });

    expect(admitted).toEqual({ valid: true, options: { count: 8, photos_per_campground: photos, rotation_interval_seconds: floor } });
    expect(refused.valid).toBe(false);
    expect(refused.valid ? [] : refused.faults).toContainEqual({
      where: '/modules/0/options/rotation_interval_seconds',
      what: expect.stringContaining('must be >='),
    });
  });

  it.each([
    { photos: 1, interval: 45 },
    { photos: 7, interval: 45 },
    { photos: 8, interval: 48 },
    { photos: 14, interval: 84 },
  ])('TST123: leaves an omitted interval at $interval s for $photos photos', ({ photos, interval }) => {
    expect(optionsOf({ photos_per_campground: photos })).toEqual({ valid: true, options: { count: 8, photos_per_campground: photos, rotation_interval_seconds: interval } });
  });

  it('TST123: takes every default from the schema when the placement omits its options', () => {
    expect(optionsOf()).toEqual({ valid: true, options: { count: 8, photos_per_campground: 6, rotation_interval_seconds: 45 } });
  });

  it.each([
    { name: 'a key of crafting’s', options: { from_newest: 5 }, where: '/modules/0/options', mentions: 'from_newest' },
    { name: 'a misspelt key', options: { photo_per_campground: 5 }, where: '/modules/0/options', mentions: 'photo_per_campground' },
    { name: 'a count given as a string', options: { count: 'eight' }, where: '/modules/0/options/count' },
    { name: 'an interval of the wrong type', options: { rotation_interval_seconds: 'fast' }, where: '/modules/0/options/rotation_interval_seconds' },
  ])('refuses $name in a camping placement', ({ options, where, mentions }) => {
    const result = optionsOf(options);

    expect(result.valid).toBe(false);
    expect(result.valid ? [] : result.faults).toContainEqual(
      expect.objectContaining({ where, ...(mentions ? { what: expect.stringContaining(mentions) } : {}) }),
    );
  });

  it('refuses camping’s key in a crafting placement and crafting’s in a camping one, and leaves the neighbours as they were', () => {
    const crafting = validateConfiguration(camping({ photos_per_campground: 3 }, 'crafting'));
    const perWeek = validateConfiguration(camping({ per_week: 2 }));
    const craftingDefaults = validateConfiguration(camping({}, 'crafting'));
    const weather = validateConfiguration(camping({ location: { lat: 42.36, lon: -71.06 } }, 'weather'));

    expect(crafting.valid).toBe(false);
    expect(crafting.valid ? [] : crafting.faults).toContainEqual(expect.objectContaining({ what: expect.stringContaining('photos_per_campground') }));
    expect(perWeek.valid).toBe(false);
    expect(perWeek.valid ? [] : perWeek.faults).toContainEqual(expect.objectContaining({ what: expect.stringContaining('per_week') }));
    expect(craftingDefaults.valid && craftingDefaults.configuration.modules[0].options).toMatchObject({ rotation_interval_seconds: 11 });
    expect(weather.valid).toBe(true);
  });
});
