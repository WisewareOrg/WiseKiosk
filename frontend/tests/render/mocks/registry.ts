import { modules as product, type ModuleEntry } from '../../../src/lib/modules';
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

/** The display's own entries are spread last, so a mock cannot take a module's name. */
export const modules: Record<string, ModuleEntry> = {
  fits: { component: Fits },
  overflows: { component: Overflows },
  'type-scale': { component: TypeScale },
  grouped: { component: Grouped },
  'bright-image': { component: BrightImage },
  unavailable: { component: Unavailable },
  throws: { component: Throws },
  read: {
    component: Read,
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
  'lit-panel': { component: LitPanel },
  card: { component: Card },
  'region-fill': { component: RegionFill },
  outlined: { component: Outlined },
  scrim: { component: Scrim },
  'gradient-fill': { component: GradientFill },
  'gradient-scrim': { component: GradientScrim },
  'modern-colour': { component: ModernColour },

  // Seed for the element-churn check's own self-test (`element-churn.spec.ts`).
  churn: { component: Churn },

  ...product,
};
