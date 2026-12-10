<!-- ChurnRebuild with one difference: the branch it swaps in contains a state marker. -->
<script lang="ts">
  const { reachable }: { reachable: boolean } = $props();

  let swapped = $state(false);

  $effect(() => {
    const timer = setInterval(() => {
      swapped = !swapped;
    }, 1000);
    return () => clearInterval(timer);
  });
</script>

{#if reachable}
  {#if swapped}
    <aside data-churn-after><span data-module-unavailable>After</span></aside>
  {:else}
    <p data-churn-before>Before</p>
  {/if}
{/if}
