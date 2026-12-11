<!--
  An image whose `src` is the placement's `src` option, for the render-policy gate's own self-test
  (`tests/render/policy/img-src.spec.ts`): the same element a module draws a photo with, taking
  whatever address the test hands it.
-->
<script lang="ts">
  import type { CommonProps } from '../../../src/lib/modules';

  const { config }: CommonProps = $props();
  const src = $derived((config as { src?: string }).src);
</script>

<div class="stub" data-stub="image-source">
  <img alt="" {src} />
</div>

<style>
  img {
    width: 20vh;
    height: 10vh;
  }
</style>
