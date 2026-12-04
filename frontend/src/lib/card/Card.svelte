<script lang="ts">
  import type { Snippet } from 'svelte';

  const {
    header,
    children,
  }: { header?: Snippet; status?: string; icon?: Snippet; children: Snippet } = $props();
</script>

<div class="card" data-card>
  {#if header}
    <div class="header" data-card-header>
      {@render header()}
    </div>
  {/if}
  {@render children()}
</div>

<style>
  .header {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-sm);
    padding-bottom: var(--space-xs);
    border-bottom: var(--divider-stroke-width) solid var(--emission-stroke);
  }
</style>
