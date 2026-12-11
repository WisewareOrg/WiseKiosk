<!--
  Mocks the shared progress bar for `src/lib/progress-bar/ProgressBar.spec.ts`, its `count`, `current` and
  optional `capacity` taken from the placement's options. With the `grow` option the count rises by one on
  every second of the held host clock, the way a morning's reads fill a day's entries.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import ProgressBar from './ProgressBar.svelte';

  let { config }: CommonProps = $props();
  const options = $derived(config as { count: number; current: number; capacity?: number; grow?: boolean });

  let ticks = $state(0);

  $effect(() => {
    if (options.grow !== true) return;
    const timer = setInterval(() => (ticks += 1), 1000);
    return () => clearInterval(timer);
  });
</script>

<ProgressBar count={options.count + ticks} current={options.current} capacity={options.capacity} />
