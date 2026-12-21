<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLAttributes } from 'svelte/elements';

  interface Props extends HTMLAttributes<HTMLDivElement> {
    /** The card has not yet been shown for the current place. */
    unseen: boolean;
    /** Value of `data-module-loading`, when set. */
    loading: string | undefined;
    /** Value of `data-module-unavailable`, when set. */
    unavailable: string | undefined;
    children: Snippet;
  }

  let { unseen, loading, unavailable, children, ...rest }: Props = $props();
</script>
