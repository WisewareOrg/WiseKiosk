<!-- @component Seed: a surface above the ceiling, spelled in a colour space Chrome preserves in computed style. -->
<script lang="ts"></script>

<div class="mock" data-mock="modern-colour">
  <p class="line">Above the ceiling</p>
</div>

<style>
  .mock {
    padding: var(--space-sm);
    background-color: oklch(0.95 0 0);
  }

  .line {
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
  }
</style>
