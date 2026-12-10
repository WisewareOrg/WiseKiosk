<!-- Changes its text on its own interval and nothing else: an update made in place. -->
<script lang="ts">
  let ticks = $state(0);

  $effect(() => {
    const timer = setInterval(() => {
      ticks += 1;
    }, 1000);
    return () => clearInterval(timer);
  });
</script>

<p data-churn-relabel>Tick {ticks}</p>
