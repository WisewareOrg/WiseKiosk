<!--
  Hosts the shared closed card for `src/lib/CardClosed.spec.ts`: a closed card beside a reference
  card holding the same three lines as live content, so the two heights can be read against each
  other. The `override` option sets a different gap on both cards, the way a consumer would; the
  `icon` option gives the closed card an icon. The host's own text alignment is left, so what is
  centred is centred by the component.
-->
<script lang="ts">
  import Card from '../../../src/lib/Card.svelte';
  import CardClosed from '../../../src/lib/CardClosed.svelte';
  import type { CommonProps } from '../../../src/lib/modules';

  let { config }: CommonProps = $props();
  const options = $derived(config as { icon?: boolean; override?: boolean });
</script>

{#snippet lines()}
  <p class="line" data-host-line>First line</p>
  <p class="line" data-host-line>Second line</p>
  <p class="line" data-host-line>Third line</p>
{/snippet}

{#snippet icon()}
  <svg viewBox="0 0 10 10" data-host-icon><rect width="10" height="10" fill="currentColor" /></svg>
{/snippet}

<div class="host" class:override={options.override === true}>
  <div data-host-reference>
    <Card>{@render lines()}</Card>
  </div>
  <div data-host-closed>
    <Card>
      <CardClosed label="Shut for the night" icon={options.icon === true ? icon : undefined} skeleton={lines} />
    </Card>
  </div>
</div>

<style>
  .host {
    display: flex;
    flex-direction: column;
    gap: var(--space-lg);
    text-align: left;
    align-items: flex-start;
  }

  .line {
    margin: 0;
  }

  .override > div > :global(.card) {
    gap: var(--space-lg);
  }
</style>
