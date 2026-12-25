<!--
  @component
  Mocks the shared mood-board shell for `src/lib/moodboard/MoodBoard.spec.ts`: the placement's `loading`,
  `unavailable` and `unseen` options are the shell's props, and its one child is a marker turn.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import MoodBoard from './MoodBoard.svelte';

  const { config }: CommonProps = $props();
  const options = $derived(config as { loading?: string; unavailable?: string; unseen?: boolean });
</script>

<MoodBoard
  loading={options.loading}
  unavailable={options.unavailable}
  unseen={options.unseen ?? false}
  module="host-shell"
>
  <p data-host-turn>a turn</p>
</MoodBoard>
