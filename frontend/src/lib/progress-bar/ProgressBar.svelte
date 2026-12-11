<script lang="ts">
  /** `capacity`, when given, is how many segments are drawn; those at or past `count` are hidden. */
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
