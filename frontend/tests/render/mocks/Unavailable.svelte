<script lang="ts">
  /**
   * A module fed by the backend, in the state its own source failing calls for: it renders the
   * unavailable box while the backend answers, and stands down to nothing while the backend
   * does not. Both arms are needed for the second to mean anything — a mock that never drew
   * the box would read as suppressed however the page behaved.
   */
  const { reachable }: { reachable: boolean } = $props();
</script>

{#if reachable}
  <div class="mock" data-mock="unavailable" data-mock-unavailable>
    <p class="line">Unavailable — this module’s own source did not answer.</p>
  </div>
{/if}

<style>
  .mock {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
  }

  .line {
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
  }
</style>
