import { describe, expect, it } from 'vitest';

import schema from '../config/schema.json';
import { FRAME_ROWS, REGION_PLACEMENTS, edgeBandLength, placementStyle } from './regions';

const rosterFromSchema = schema.properties.modules.items.properties.region.enum;

describe('the region roster', () => {
  it('is the schema enum, exactly — the frame lays out every region offered and no other', () => {
    expect(Object.keys(REGION_PLACEMENTS).sort()).toEqual([...rosterFromSchema].sort());
  });

  it('places every region somewhere', () => {
    for (const region of rosterFromSchema) {
      const style = placementStyle(region as keyof typeof REGION_PLACEMENTS);
      expect(style).toContain('grid-column:');
      expect(style).toContain('grid-row:');
    }
  });
});

describe('the height a region hands its content', () => {
  // Deliberately independent of regions.ts: the contract's three frame-set bands, stated again as the oracle.
  const FRAME_SET = ['upper_third', 'middle_center', 'lower_third'];
  const minHeight = (region: string) =>
    /(?:^|;)--content-min-height:([^;]*)(?:;|$)/.exec(placementStyle(region as keyof typeof REGION_PLACEMENTS))?.[1];

  it.each(rosterFromSchema.map((region) => [region, FRAME_SET.includes(region) ? '0' : 'auto']))(
    'sets --content-min-height on %s to %s: 0 where the frame sets the height, auto where the content does',
    (region, value) => {
      expect(minHeight(region)).toBe(value);
    },
  );
});

describe('the height a region declares against the frame rows', () => {
  const tracks = FRAME_ROWS.split(/\s+(?![^(]*\))/);

  it.each(Object.entries(REGION_PLACEMENTS))('declares %s as frame-set exactly when its row track is not auto', (_region, placement) => {
    expect(placement.height).toBe(tracks[Number(placement.row) - 1] === 'auto' ? 'content' : 'frame');
  });
});

describe('the edge band', () => {
  it('reads a declared depth as a percentage of the display height', () => {
    expect(edgeBandLength(3)).toBe('3vh');
    expect(edgeBandLength(0)).toBe('0vh');
  });

  it('assumes none where the configuration declares none', () => {
    expect(edgeBandLength(undefined)).toBe('0px');
  });
});
