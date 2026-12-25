<!-- @component A row of segments, one filled, that shows the position of a rotation. -->

<script lang="ts">
  /**
   * `capacity` is the number of segments the bar always draws; segments beyond `count` are hidden, so
   * a reply that changes the count changes no element
   * (TST117<!-- A routine update neither adds nor removes an element -->).
   */
  const { count, current, capacity }: { count: number; current: number; capacity?: number | undefined } = $props();

  const segments = $derived(Array.from({ length: Math.max(count, capacity ?? count) }, (_unused, index) => index));
</script>

<div class="progress" data-progress>
  {#each segments as index (index)}
    <span class={['segment', { filled: index === current, unused: index >= count }]} data-progress-segment></span>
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

  .segment.unused {
    display: none;
  }

  .segment.filled {
    background: var(--emission-content);
  }
</style>
