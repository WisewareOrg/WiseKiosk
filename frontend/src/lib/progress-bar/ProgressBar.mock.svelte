<!--
  Mocks the shared progress bar for `src/lib/progress-bar/ProgressBar.spec.ts`, its `count`, `current` and
  optional `capacity` taken from the placement's options. With the `step` option the count moves by that
  much on every second of the held host clock: +1 as a morning's reads fill a day's entries, -1 as a
  day's rollover empties them.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import ProgressBar from './ProgressBar.svelte';

  let { config }: CommonProps = $props();
  const options = $derived(config as { count: number; current: number; capacity?: number; step?: number });

  let ticks = $state(0);

  $effect(() => {
    if (options.step === undefined) return;
    const timer = setInterval(() => (ticks += options.step as number), 1000);
    return () => clearInterval(timer);
  });
</script>

<ProgressBar count={options.count + ticks} current={options.current} capacity={options.capacity} />
