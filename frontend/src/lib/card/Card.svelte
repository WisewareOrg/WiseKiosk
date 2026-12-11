<script lang="ts">
  import type { Snippet } from 'svelte';

  /**
   * With a `status`, the card shows it and `icon` in place of `children`, which are drawn hidden so
   * the card keeps their footprint. The frame and body take the height the card is given and may
   * shrink below their content. The `footer` sits outside what the status hides, and the card
   * draws the same elements whether or not a status shows.
   */
  const {
    header,
    status,
    icon,
    footer,
    children,
  }: { header?: Snippet; status?: string; icon?: Snippet; footer?: Snippet; children: Snippet } = $props();
</script>

<div class="card" data-card>
  {#if header}
    <div class="header" data-card-header>
      {@render header()}
    </div>
  {/if}
  <div class="frame">
    <div class="body" data-card-body class:covered={status !== undefined} aria-hidden={status !== undefined ? 'true' : undefined}>
      {@render children()}
    </div>
    <div class="status" class:shown={status !== undefined} data-card-status={status !== undefined ? '' : undefined}>
      {#if icon}
        <span class="status-icon" aria-hidden="true">{@render icon()}</span>
      {/if}
      <span class="status-label section-label" data-card-status-label={status !== undefined ? '' : undefined}>{status ?? ''}</span>
    </div>
  </div>
  {#if footer}
    {@render footer()}
  {/if}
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

  .frame {
    position: relative;
    display: flex;
    flex-direction: column;
    flex: 1 1 auto;
    min-height: 0;
    gap: inherit;
  }

  .body {
    display: flex;
    flex-direction: column;
    flex: 1 1 auto;
    min-height: 0;
    gap: inherit;
  }

  .body.covered {
    visibility: hidden;
  }

  .status {
    display: none;
    position: absolute;
    inset: 0;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-sm);
    text-align: center;
  }

  .status.shown {
    display: flex;
  }

  .status-icon {
    width: var(--type-annotation);
    height: var(--type-annotation);
    color: var(--emission-content);
  }

  .status-icon :global(svg) {
    width: 100%;
    height: 100%;
  }

  .status-label {
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
  }
</style>
