<script lang="ts">
  import type { Snippet } from 'svelte';

  /**
   * `skeleton` is drawn hidden, so the closed card keeps the footprint of a filled one. Render this
   * directly in a `Card`'s body: its spacing inherits the card's gap.
   */
  const { label, icon, skeleton }: { label: string; icon?: Snippet; skeleton: Snippet } = $props();
</script>

<div class="frame">
  <div class="skeleton" aria-hidden="true">
    {@render skeleton()}
  </div>
  <div class="closed" data-closed>
    {#if icon}
      <span class="closed-icon" aria-hidden="true">{@render icon()}</span>
    {/if}
    <span class="closed-label section-label" data-closed-label>{label}</span>
  </div>
</div>

<style>
  .frame {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: inherit;
  }

  .skeleton {
    display: flex;
    flex-direction: column;
    gap: inherit;
    visibility: hidden;
  }

  .closed {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-sm);
    text-align: center;
  }

  .closed-icon {
    width: var(--type-annotation);
    height: var(--type-annotation);
    color: var(--emission-content);
  }

  .closed-icon :global(svg) {
    width: 100%;
    height: 100%;
  }

  .closed-label {
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
  }
</style>
