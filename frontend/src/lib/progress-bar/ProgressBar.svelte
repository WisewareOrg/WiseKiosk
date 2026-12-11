<script lang="ts">
  /**
   * `capacity`, when given, is the least number of segments drawn: the bar draws the larger of
   * `capacity` and `count`, and hides those at or past `count`.
   */
  const { count, current, capacity }: { count: number; current: number; capacity?: number } = $props();

  const segments = $derived(Array.from({ length: Math.max(count, capacity ?? 0) }, (_unused, index) => index));
</script>

<div class="progress" data-progress>
  {#each segments as index (index)}
    <span class="segment" class:filled={index === current}
      class:hidden={index >= count}
      data-progress-segment></span>
  {/each}
</div>

<style>
  .progress {
    display: flex;
    gap: var(--space-xs);
  }

  .segment {
    flex: 1;
    height: var(--divider-stroke-width);
    background: var(--emission-stroke);
  }

  .segment.hidden {
    display: none;
  }

  .segment.filled {
    background: var(--emission-content);
  }
</style>
