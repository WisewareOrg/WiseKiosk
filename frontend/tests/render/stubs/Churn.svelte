<!-- Updates once a second, as the placement's `update` option says: `relabel` changes its text in
     place, `rebuild` swaps one element for another, and `marked` makes that swap with a state marker
     inside what it swaps in. -->
<script lang="ts">
  import type { CommonProps } from '../../../src/lib/modules';

  const { config }: CommonProps = $props();
  const update = $derived((config as { update?: string }).update);

  let ticks = $state(0);

  $effect(() => {
    const timer = setInterval(() => (ticks += 1), 1000);
    return () => clearInterval(timer);
  });
</script>

{#if update === 'relabel'}
  <p data-churn>Tick {ticks}</p>
{:else if ticks === 0}
  <p data-churn-before>Before</p>
{:else if update === 'marked'}
  <aside data-churn-after><span data-module-unavailable>After</span></aside>
{:else}
  <aside data-churn-after>After</aside>
{/if}
