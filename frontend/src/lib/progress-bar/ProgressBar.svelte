<script lang="ts">
  const { count, current }: { count: number; current: number } = $props();

  const segments = $derived(Array.from({ length: count }, (_unused, index) => index));
</script>

<div class="progress" data-progress>
  {#each segments as index (index)}
    <span class="segment" class:filled={index === current} data-progress-segment></span>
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

  .segment.filled {
    background: var(--emission-content);
  }
</style>
