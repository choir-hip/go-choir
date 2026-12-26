<script lang="ts">
  // Exit choice shown through the shell modal (lib/modal.ts + ModalHost.svelte):
  // one modal at a time, above every window/launcher, focus trap/autofocus, Esc
  // and backdrop cancel, focus return, and one settle on teardown/unmount.
  export let kind: 'logout-confirm' | 'account-switch-confirm' = 'logout-confirm';
  export let message = '';
  export let close: (result?: unknown) => void;

  const isAccountSwitch = kind === 'account-switch-confirm';
</script>

<div class="layout-exit-choice" data-desktop-layout-choice data-desktop-layout-choice-kind={kind}>
  <p>{message}</p>
  <div class="layout-exit-choice-actions">
    <button type="button" data-desktop-layout-stay data-modal-autofocus on:click={() => close(undefined)}>
      Stay
    </button>
    {#if isAccountSwitch}
      <button type="button" data-desktop-layout-confirm-switch on:click={() => close('discard')}>
        Switch and discard
      </button>
    {:else}
      <button type="button" data-desktop-layout-confirm-logout on:click={() => close('discard')}>
        Sign out and discard
      </button>
    {/if}
  </div>
</div>

<style>
  .layout-exit-choice {
    display: grid;
    gap: 0.85rem;
    padding: 1.1rem 1.2rem;
  }

  .layout-exit-choice p {
    margin: 0;
    line-height: 1.45;
  }

  .layout-exit-choice-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    justify-content: flex-end;
  }

  .layout-exit-choice button {
    min-height: 2.35rem;
    border: 0;
    border-radius: var(--choir-radius-control-sm, 12px);
    background: var(--choir-state-selected, #333);
    color: var(--choir-text-accent, #fff);
    cursor: pointer;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 800;
    padding: 0.45rem 0.75rem;
  }
</style>
