import type { Component } from 'svelte';

import { modules as product, type CommonProps, type ModuleEntry } from '../../../src/lib/modules';
import BrightImage from './BrightImage.svelte';
import Card from './Card.svelte';
import Churn from './Churn.svelte';
import Fits from './Fits.svelte';
import GradientFill from './GradientFill.svelte';
import GradientScrim from './GradientScrim.svelte';
import Grouped from './Grouped.svelte';
import LibCardHost from '../../../src/lib/card/Card.mock.svelte';
import LibCarouselHost from '../../../src/lib/moodboard/Carousel.mock.svelte';
import LibMoodBoardHost from '../../../src/lib/moodboard/MoodBoard.mock.svelte';
import LibMarqueeHost from '../../../src/lib/marquee/Marquee.mock.svelte';
import LibProgressBarHost from '../../../src/lib/progress-bar/ProgressBar.mock.svelte';
import LitPanel from './LitPanel.svelte';
import ModernColour from './ModernColour.svelte';
import Outlined from './Outlined.svelte';
import Overflows from './Overflows.svelte';
import Read from './Read.svelte';
import RegionFill from './RegionFill.svelte';
import Scrim from './Scrim.svelte';
import Throws from './Throws.svelte';
import TypeScale from './TypeScale.svelte';
import Unavailable from './Unavailable.svelte';

/** A module entry for a mock that takes no props: it draws the same whatever the host hands it. */
function plain(component: Component<Record<string, never>>): ModuleEntry {
  return { component: component as unknown as Component<CommonProps> };
}

/** The display's own entries are spread last, so a mock cannot take a module's name. */
export const modules: Record<string, ModuleEntry> = {
  fits: plain(Fits),
  overflows: plain(Overflows),
  'type-scale': plain(TypeScale),
  grouped: plain(Grouped),
  'bright-image': plain(BrightImage),
  unavailable: { component: Unavailable },
  throws: { component: Throws },
  read: {
    component: Read,
    /** Reads the backend's `/api/read` route, folding the call's own options into the request. */
    read: async (_config, options) => {
      const answer = await fetch('/api/read', { method: 'POST', body: '{}', ...options });
      return { status: answer.status, data: await answer.json() };
    },
    readIntervalMs: 60_000,
  },

  // Hosts for the shared components' own render specs: each `.mock.svelte` sits beside its component.
  'lib-card': { component: LibCardHost },
  'lib-carousel': { component: LibCarouselHost },
  'lib-marquee': { component: LibMarqueeHost },
  'lib-mood-board': { component: LibMoodBoardHost },
  'lib-progress-bar': { component: LibProgressBarHost },

  // Seeds. A fixture placing one of these is asserting that the emission scan reports it.
  'lit-panel': plain(LitPanel),
  card: plain(Card),
  'region-fill': plain(RegionFill),
  outlined: plain(Outlined),
  scrim: plain(Scrim),
  'gradient-fill': plain(GradientFill),
  'gradient-scrim': plain(GradientScrim),
  'modern-colour': plain(ModernColour),

  // Seed for the element-churn check's own self-test (`element-churn.spec.ts`).
  churn: { component: Churn },

  ...product,
};
