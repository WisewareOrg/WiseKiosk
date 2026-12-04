<!--
  Mocks the shared progress bar for `src/lib/progress-bar/ProgressBar.spec.ts`, its `count` and `current` taken
  from the placement's options.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import ProgressBar from './ProgressBar.svelte';

  let { config }: CommonProps = $props();
  const { count, current } = $derived(config as { count: number; current: number });
</script>

<ProgressBar {count} {current} />
