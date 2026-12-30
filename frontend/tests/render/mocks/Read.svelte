<!--
  @component A module fed by the backend through the host's read loop: it shows the state of the payload the host
  hands it and, once read, the `shown` its route answered.
-->
<script lang="ts">
  import type { CommonProps } from '../../../src/lib/modules';

  const { payload }: CommonProps = $props();
</script>

<p data-mock="read">{payload?.state === 'ok' ? (payload.data as { shown: string }).shown : payload?.state}</p>
