<!-- Swaps one element for another on its own interval: an update made by rebuilding. -->
<script lang="ts">
  let swapped = $state(false);

  $effect(() => {
    const timer = setInterval(() => {
      swapped = !swapped;
    }, 1000);
    return () => clearInterval(timer);
  });
</script>

{#if swapped}
  <aside data-churn-after>After</aside>
{:else}
  <p data-churn-before>Before</p>
{/if}
