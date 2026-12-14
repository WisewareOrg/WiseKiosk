<script lang="ts">
  import type { CraftingOptions } from '../../config/types';
  import Card from '../../lib/card/Card.svelte';
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';
  import { postApiCraftingPhoto } from '../../lib/boundary/client';
  import type { CommonProps } from '../../lib/modules';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import type { CraftingProps } from './props';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  const cfg = $derived(config as Required<CraftingOptions>);
  const reading = $derived(payload as CraftingProps['payload']);

  /** Schema default filled by ajv's `useDefaults` (vite-plugin-config-validator.ts). */
  const rotationSeconds = $derived(cfg.rotation_interval_seconds as number);

  /** The most turns the three crafts can add up to; the bar draws this many slots. */
  const capacity = $derived(
    (cfg.knitting.count as number) + (cfg.sewing.count as number) + (cfg.quilting.count as number),
  );

  const clock = createMarqueeClock();

  let tick = $state(0);

  const entries = $derived(reading.state === 'ok' ? reading.data.entries : []);
  const shownPhoto = $derived(entries.length > 0 ? entries[tick % entries.length].photo : undefined);

  /** The object URL of the photo shown, made from the bytes the photo route answers and revoked once
      the entry is no longer shown. */
  let photoSrc = $state<string | undefined>(undefined);
  $effect(() => {
    const path = shownPhoto;
    photoSrc = undefined;
    if (path === undefined) return;
    const asking = new AbortController();
    let made: string | undefined;
    postApiCraftingPhoto({ path }, { signal: asking.signal })
      .then((answer) => {
        if (answer.status !== 200 || asking.signal.aborted) return;
        made = URL.createObjectURL(answer.data);
        photoSrc = made;
      })
      .catch(() => undefined);
    return () => {
      asking.abort();
      if (made !== undefined) URL.revokeObjectURL(made);
    };
  });
  $effect(() => {
    clock.start();
    const advance = setInterval(() => {
      tick++;
      clock.start();
    }, rotationSeconds * 1000);
    return () => clearInterval(advance);
  });
</script>

{#if reachable}
  <div class="crafting" data-crafting>
    {#if reading.state === 'loading'}
      <p class="waiting" data-module-loading>Reading projects…</p>
    {:else if reading.state === 'unavailable'}
      <p class="waiting" data-module-unavailable>{reading.failure.message}</p>
    {:else}
      {@const turn = tick % entries.length}
      {@const entry = entries[turn]}
      {@const title = entry.title ?? '\u00a0'}
      <Card status={entry.available ? undefined : entry.message}>
        {#snippet header()}
          <span class="title-column">
            <span class="title section-label" data-crafting-title use:clock.marquee={title}
              >{title}</span
            >
          </span>
        {/snippet}
        <img class="photo" data-crafting-photo src={photoSrc} alt="" />
        {#snippet footer()}
          <ProgressBar count={entries.length} current={turn} {capacity} />
        {/snippet}
      </Card>
    {/if}
  </div>
{/if}

<style>
  .crafting {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    width: var(--frame-column-width);
    min-height: 0;
    text-align: left;
  }

  .waiting {
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
  }

  .title-column {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
  }

  .title {
    display: inline-block;
    white-space: nowrap;
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
  }

  .photo {
    display: block;
    width: 100%;
    aspect-ratio: 1;
    min-height: 0;
    object-fit: cover;
  }
</style>
