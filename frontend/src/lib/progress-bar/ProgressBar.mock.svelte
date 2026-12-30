<!--
  @component
  Mocks the shared progress bar for `src/lib/progress-bar/ProgressBar.spec.ts`, its `count`, `current` and optional `capacity`
  taken from the placement's options.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import ProgressBar from './ProgressBar.svelte';

  const { config }: CommonProps = $props();
  const { count, current, capacity } = $derived(config as { count: number; current: number; capacity?: number });
</script>

<ProgressBar {count} {current} {capacity} />
