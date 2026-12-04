<script lang="ts">
  import type { Snippet } from 'svelte';

  /**
   * With a `status`, the card shows it and `icon` in place of `children`, which are drawn hidden so
   * the card keeps their footprint.
   */
  const {
    header,
    status,
    icon,
    children,
  }: { header?: Snippet; status?: string; icon?: Snippet; children: Snippet } = $props();
</script>

<div class="card" data-card>
  {#if header}
    <div class="header" data-card-header>
      {@render header()}
    </div>
  {/if}
  {#if status !== undefined}
    <div class="frame">
      <div class="body" aria-hidden="true">
        {@render children()}
      </div>
      <div class="status" data-card-status>
        {#if icon}
          <span class="status-icon" aria-hidden="true">{@render icon()}</span>
        {/if}
        <span class="status-label section-label" data-card-status-label>{status}</span>
      </div>
    </div>
  {:else}
    {@render children()}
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
    gap: inherit;
  }

  .body {
    display: flex;
    flex-direction: column;
    gap: inherit;
    visibility: hidden;
  }

  .status {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-sm);
    text-align: center;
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
