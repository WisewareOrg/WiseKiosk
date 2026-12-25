<!-- @component The card a module draws its reading in: a header, a body that a status conceals, and a footer. -->

<script lang="ts">
  import type { Snippet } from 'svelte';

  /**
   * The card draws the same elements in every state; a `status` hides `children` and shows itself
   * over their footprint; a `footer` is never hidden.
   */
  const {
    header,
    status,
    icon,
    footer,
    children,
  }: {
    header?: Snippet | undefined;
    status?: string | undefined;
    icon?: Snippet | undefined;
    footer?: Snippet | undefined;
    children: Snippet;
  } = $props();
</script>

<div class="card" data-card>
  {#if header}
    <div class="header" data-card-header>
      {@render header()}
    </div>
  {/if}
  <div class="frame">
    <div class={['body', { concealed: status !== undefined }]} aria-hidden={status !== undefined ? 'true' : undefined}>
      {@render children()}
    </div>
    <div class={['status', { concealed: status === undefined }]} data-card-status>
      {#if icon}
        <span class="status-icon" aria-hidden="true">{@render icon()}</span>
      {/if}
      <span class="status-label section-label" data-card-status-label>{status}</span>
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
    gap: inherit;
    min-height: 0;
  }

  .body {
    display: flex;
    flex-direction: column;
    gap: inherit;
    min-height: 0;
  }

  .concealed {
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
