<!-- @component A module whose content fits any region it is given. -->
<script lang="ts"></script>

<div class="mock" data-mock="fits">
  <p class="line">Fits</p>
</div>

<style>
  .mock {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
  }

  .line {
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
  }
</style>
