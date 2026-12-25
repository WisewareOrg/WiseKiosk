<!-- @component Updates once a second, in the way its placement's `update` option names. -->
<script lang="ts">
  import type { CommonProps } from '../../../src/lib/modules';

  const { config }: CommonProps = $props();
  const update = $derived((config as { update?: string }).update);

  let ticks = $state(0);

  $effect(() => {
    const timer = globalThis.setInterval(() => {
      ticks += 1;
    }, 1000);
    return () => {
      globalThis.clearInterval(timer);
    };
  });
</script>

{#if update === 'relabel'}
  <p data-churn>Tick {ticks}</p>
{:else if ticks === 0}
  <p data-churn-before>Before</p>
{:else if update === 'rebuild'}
  <aside data-churn-after>After</aside>
{:else}
  <aside data-churn-after><span data-module-unavailable>After</span></aside>
{/if}
{#if update === 'marked-then-plain' && ticks >= 2}
  <div data-churn-plain></div>
{/if}
