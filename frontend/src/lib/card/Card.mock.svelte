<!--
  Mocks the shared card for `src/lib/card/Card.spec.ts`: three body lines, and a header band of two
  items where the placement's `header` option is true. With the `status` option it renders a status
  card beside a reference card holding the same three lines as live content, so the two heights can
  be read against each other; the `icon` option gives the status card an icon, and the `override`
  option sets a different gap on both cards, the way a consumer would. The `footer` option gives
  every card a one-line footer. The `toggle` option renders one card with a header and a footer whose
  status shows on every other second of the held host clock, starting with the first. The `fill` option
  renders one card with a header and a footer as the only child of a column-flex host given a height
  below the card's content. The mock's own
  text alignment is left, so what is centred is centred by the component.
-->
<script lang="ts">
  import Card from './Card.svelte';
  import type { CommonProps } from '../modules';

  let { config }: CommonProps = $props();
  const options = $derived(
    config as { header?: boolean; status?: boolean; icon?: boolean; override?: boolean; footer?: boolean; toggle?: boolean; fill?: boolean },
  );

  let ticks = $state(0);

  $effect(() => {
    if (options.toggle !== true) return;
    const timer = setInterval(() => (ticks += 1), 1000);
    return () => clearInterval(timer);
  });
</script>

{#snippet header()}
  <span data-host-header-start>Start</span>
  <span data-host-header-end>End</span>
{/snippet}

{#snippet lines()}
  <p class="line" data-host-line>First line</p>
  <p class="line" data-host-line>Second line</p>
  <p class="line" data-host-line>Third line</p>
{/snippet}

{#snippet footer()}
  <p class="line" data-host-footer>Footer line</p>
{/snippet}

{#snippet icon()}
  <svg viewBox="0 0 10 10" data-host-icon><rect width="10" height="10" fill="currentColor" /></svg>
{/snippet}

{#if options.fill === true}
  <div class="host" data-host-fill>
    <Card {header} {footer}>{@render lines()}</Card>
  </div>
{:else if options.toggle === true}
  <Card {header} {footer} status={ticks % 2 === 1 ? 'Shut for the night' : undefined}>{@render lines()}</Card>
{:else if options.status === true}
  <div class="pair" class:override={options.override === true}>
    <div data-host-reference>
      <Card footer={options.footer === true ? footer : undefined}>{@render lines()}</Card>
    </div>
    <div data-host-status>
      <Card
        status="Shut for the night"
        icon={options.icon === true ? icon : undefined}
        footer={options.footer === true ? footer : undefined}>{@render lines()}</Card
      >
    </div>
  </div>
{:else}
  <Card
    header={options.header === true ? header : undefined}
    footer={options.footer === true ? footer : undefined}>{@render lines()}</Card
  >
{/if}

<style>
  .line {
    margin: 0;
  }

  .host {
    display: flex;
    flex-direction: column;
    height: 8em;
  }

  .pair {
    display: flex;
    flex-direction: column;
    gap: var(--space-lg);
    text-align: left;
    align-items: flex-start;
  }

  .override > div > :global(.card) {
    gap: var(--space-lg);
  }
</style>
