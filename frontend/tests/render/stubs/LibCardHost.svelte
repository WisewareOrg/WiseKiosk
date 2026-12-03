<!--
  Hosts the shared card for `src/lib/Card.spec.ts`: three body lines, and a header band of two items
  where the placement's `header` option is true.
-->
<script lang="ts">
  import Card from '../../../src/lib/Card.svelte';
  import type { CommonProps } from '../../../src/lib/modules';

  let { config }: CommonProps = $props();
  const withHeader = $derived((config as { header?: boolean }).header === true);
</script>

{#snippet header()}
  <span data-host-header-start>Start</span>
  <span data-host-header-end>End</span>
{/snippet}

{#if withHeader}
  <Card {header}>
    <p class="line" data-host-line>First line</p>
    <p class="line" data-host-line>Second line</p>
    <p class="line" data-host-line>Third line</p>
  </Card>
{:else}
  <Card>
    <p class="line" data-host-line>First line</p>
    <p class="line" data-host-line>Second line</p>
    <p class="line" data-host-line>Third line</p>
  </Card>
{/if}

<style>
  .line {
    margin: 0;
  }
</style>
