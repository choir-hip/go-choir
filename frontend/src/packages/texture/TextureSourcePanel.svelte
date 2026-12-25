<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import {
    sourceEntityID,
    sourceEntityKindLabel,
    sourceEntityTitle,
    sourceEvidenceState,
    sourceEvidenceStateLabel,
  } from '../../lib/app-sdk';
  import { modelProvenanceRows, modelSwitchLines, searchProvenanceRows } from './texture-model-provenance';

  export let currentDoc = null;
  export let isPublishedReadOnly = false;
  export let sourceEntities = [];
  export let sourceSummary = null;
  export let sourceStructures = [];
  export let sourceDecisions = [];
  export let editEvidence = null;
  export let sourceDiagnosisPending = false;
  export let sourcePanelError = '';
  export let modelProvenance = null;
  export let modelProvenancePending = false;
  export let modelProvenanceError = '';

  const dispatch = createEventDispatcher();

  $: heading = `${sourceEntities.length} represented source${sourceEntities.length === 1 ? '' : 's'}`;

  $: modelRows = modelProvenanceRows(modelProvenance);
  $: modelSwitches = modelSwitchLines(modelProvenance);
  $: searchRows = searchProvenanceRows(modelProvenance);
  $: modelRunsNote = modelProvenance
    ? `${Number(modelProvenance.runs_served) || 0} of ${Number(modelProvenance.runs) || 0} runs recorded`
    : '';
</script>

<section class="source-panel" data-texture-source-diagnostics>
  <div class="source-panel-heading">
    <div>
      <p class="eyebrow">Sources</p>
      <h3>{heading}</h3>
    </div>
    <button
      type="button"
      class="secondary-action"
      data-texture-load-diagnosis
      on:click={() => dispatch('diagnosis')}
      disabled={!currentDoc || isPublishedReadOnly}
    >
      {sourceDiagnosisPending ? 'Cancel diagnosis' : 'Diagnosis'}
    </button>
  </div>

  {#if sourcePanelError}
    <span class="source-panel-error" role="alert">{sourcePanelError}</span>
  {/if}

  {#if sourceEntities.length}
    <div class="source-entity-list" data-texture-source-entities>
      {#each sourceEntities as entity}
        <button
          type="button"
          class="source-entity-chip"
          data-texture-source-entity-chip
          on:click={() => dispatch('source-entity-open', { entity })}
        >
          <strong>{sourceEntityTitle(entity)}</strong>
          <span>{sourceEntityKindLabel(entity.kind)}</span>
          <span class="source-evidence-state" data-texture-source-evidence-state>{sourceEvidenceStateLabel(sourceEvidenceState(entity) || 'available')}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if sourceSummary}
    <div class="source-diagnosis-facts" data-texture-diagnosis-summary>
      <span>{sourceSummary.revisionCount} revisions</span>
      <span>{sourceSummary.runCount} runs</span>
      {#if sourceSummary.latestVersion}
        <span>{sourceSummary.latestVersion}</span>
      {/if}
      {#if sourceSummary.errorCount}
        <span>{sourceSummary.errorCount} errors</span>
      {/if}
      {#if sourceSummary.tableCount}
        <span>{sourceSummary.tableCount} tables</span>
      {/if}
      {#if sourceSummary.sourceMarkerCount}
        <span>{sourceSummary.sourceMarkerCount} source markers</span>
      {/if}
    </div>
  {/if}

  <div class="source-model-policy" data-texture-source-model-provenance>
    <div class="source-artifact-heading">
      <span class="evidence-label">Models</span>
      <strong>{modelProvenancePending ? 'Reading runs' : 'Served this document'}</strong>
    </div>
    {#if modelProvenanceError}
      <p class="source-model-error" role="status">{modelProvenanceError}</p>
    {:else if modelRows.length}
      <dl>
        {#each modelRows as row}
          <div data-texture-source-model-role={row.role}>
            <dt>{row.label}</dt>
            {#each row.models as model}
              <dd data-texture-source-model={model.key} data-texture-source-model-delegate={model.delegate ? '' : undefined}>
                <span class="source-model-name">{model.name}</span>
                {#if model.detail}<span class="source-model-detail">{model.detail}</span>{/if}
              </dd>
            {/each}
          </div>
        {/each}
      </dl>
      {#if modelSwitches.length}
        <ul class="source-model-switches" data-texture-source-model-switches>
          {#each modelSwitches as line}
            <li>{line}</li>
          {/each}
        </ul>
      {/if}
      {#if modelRunsNote}<p class="source-model-error">{modelRunsNote}</p>{/if}
    {:else}
      <p class="source-model-error" role="status">{modelProvenancePending ? 'Loading served models...' : 'No served models recorded for this document.'}</p>
    {/if}
  </div>

  <div class="source-model-policy" data-texture-source-search-provenance>
    <div class="source-artifact-heading">
      <span class="evidence-label">Search</span>
      <strong>{modelProvenancePending ? 'Reading runs' : 'Served this document'}</strong>
    </div>
    {#if searchRows.length}
      <dl>
        {#each searchRows as row}
          <div data-texture-source-search-role={row.role}>
            <dt>{row.label}</dt>
            {#each row.providers as provider}
              <dd data-texture-source-search-provider={provider.key}>
                <span class="source-model-name">{provider.name}</span>
                {#if provider.detail}<span class="source-model-detail">{provider.detail}</span>{/if}
              </dd>
            {/each}
          </div>
        {/each}
      </dl>
    {:else}
      <p class="source-model-error" role="status">{modelProvenancePending ? 'Loading search providers...' : 'No search providers recorded for this document.'}</p>
    {/if}
  </div>

  {#if sourceStructures.length}
    <div class="source-structure-evidence" data-texture-structure-summary>
      <div class="source-artifact-heading">
        <span class="evidence-label">Revision structure</span>
        <strong>{sourceStructures.length} bounded summaries</strong>
      </div>
      {#each sourceStructures as structure}
        <article
          class="source-structure-card"
          data-texture-structure-revision
          data-revision-id={structure.revisionID}
          data-version={structure.version}
        >
          <div>
            <strong>{structure.version || 'revision'}</strong>
            {#if structure.revisionID}
              <span>{structure.revisionID.slice(0, 8)}</span>
            {/if}
          </div>
          <dl>
            <div>
              <dt>tables</dt>
              <dd>{structure.tableCount}</dd>
            </div>
            <div>
              <dt>rows</dt>
              <dd>{structure.tableRowCount}</dd>
            </div>
            <div>
              <dt>sources</dt>
              <dd>{structure.sourceMarkerCount}</dd>
            </div>
            <div>
              <dt>hash</dt>
              <dd>{structure.contentHash.slice(0, 19)}</dd>
            </div>
          </dl>
          {#if structure.tables.length}
            <div class="source-table-signatures" data-texture-table-signatures>
              {#each structure.tables as table}
                <span
                  data-texture-table-signature
                  data-table-index={table.index}
                  data-table-signature={table.signature}
                >
                  table {table.index + 1}: L{table.startLine}-{table.endLine}, {table.columnCount}c/{table.rowCount}r, {table.signature.slice(0, 19)}
                </span>
              {/each}
            </div>
          {/if}
        </article>
      {/each}
    </div>
  {/if}

  {#if sourceDecisions.length}
    <div class="texture-decision-evidence" data-texture-decisions>
      <div class="source-artifact-heading">
        <span class="evidence-label">Texture decisions</span>
        <strong>{sourceDecisions.length} off-document note{sourceDecisions.length === 1 ? '' : 's'}</strong>
      </div>
      {#each sourceDecisions as decision}
        <article
          class="texture-decision-card"
          data-texture-decision
          data-decision-id={decision.decisionID}
          data-decision-kind={decision.kind}
        >
          <div>
            <strong>{decision.kind || 'decision'}</strong>
            {#if decision.createdAt}
              <span>{decision.createdAt}</span>
            {/if}
          </div>
          <p>{decision.reason}</p>
          {#if decision.nextAction}
            <p class="decision-next">{decision.nextAction}</p>
          {/if}
          {#if decision.evidenceRefs.length}
            <div class="decision-refs" data-texture-decision-refs>
              {#each decision.evidenceRefs as ref}
                <span>{ref}</span>
              {/each}
            </div>
          {/if}
        </article>
      {/each}
    </div>
  {/if}

  {#if editEvidence}
    <div class="source-edit-evidence" data-texture-edit-evidence>
      <div>
        <span class="evidence-label">Edit evidence</span>
        <strong>{editEvidence.version || 'revision'}</strong>
        {#if editEvidence.author}
          <span>{editEvidence.author}</span>
        {/if}
      </div>
      <dl>
        {#if editEvidence.contextMode}
          <div data-texture-edit-context-mode>
            <dt>context</dt>
            <dd>{editEvidence.contextMode}</dd>
          </div>
        {/if}
        {#if editEvidence.operation}
          <div data-texture-edit-operation>
            <dt>operation</dt>
            <dd>{editEvidence.operation}</dd>
          </div>
        {/if}
        {#if editEvidence.promptChars !== null}
          <div data-texture-edit-prompt-chars>
            <dt>prompt chars</dt>
            <dd>{editEvidence.promptChars}</dd>
          </div>
        {/if}
        {#if editEvidence.editCount !== null}
          <div data-texture-edit-count>
            <dt>edits</dt>
            <dd>{editEvidence.editCount}</dd>
          </div>
        {/if}
        {#if editEvidence.deltaChars !== null}
          <div data-texture-edit-delta-chars>
            <dt>delta chars</dt>
            <dd>{editEvidence.deltaChars}</dd>
          </div>
        {/if}
        {#if editEvidence.latencyMs !== null}
          <div data-texture-edit-latency-ms>
            <dt>latency ms</dt>
            <dd>{editEvidence.latencyMs}</dd>
          </div>
        {/if}
      </dl>
    </div>
  {/if}

</section>

<style>
  .source-panel {
    flex: 0 0 auto;
    display: grid;
    gap: 0.62rem;
    padding: 0.74rem 0.86rem;
    border-bottom: 1px solid var(--choir-border-strong);
    background: var(--choir-surface-card);
    color: var(--choir-text-primary);
  }

  .source-panel-heading {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.7rem;
    min-width: 0;
  }

  .source-panel-heading h3 {
    margin: 0.12rem 0 0;
    color: var(--choir-text-primary);
    font-size: 0.92rem;
    line-height: 1.2;
  }

  .eyebrow {
    margin: 0 0 0.35rem;
    color: var(--choir-text-accent);
    font-size: 0.72rem;
    font-weight: 800;
    letter-spacing: 0.16em;
    text-transform: uppercase;
  }

  .source-diagnosis-facts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }

  .source-diagnosis-facts span {
    border: 1px solid var(--choir-border-strong);
    border-radius: 999px;
    padding: 0.18rem 0.46rem;
    color: var(--choir-text-accent);
    background: var(--choir-state-selected);
    font-size: 0.72rem;
    font-weight: 720;
  }

  .source-edit-evidence {
    display: grid;
    gap: 0.52rem;
    border: 1px solid var(--choir-border-strong);
    border-radius: 8px;
    padding: 0.58rem;
    background: rgba(255, 255, 255, 0.045);
  }

  .source-model-policy {
    display: grid;
    gap: 0.46rem;
    border: 1px solid var(--choir-border-strong);
    border-radius: 8px;
    padding: 0.56rem;
    background: rgba(255, 255, 255, 0.045);
  }

  .source-model-policy dl {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr));
    gap: 0.36rem;
    margin: 0;
  }

  .source-model-policy div {
    min-width: 0;
  }

  .source-model-policy dt {
    color: var(--choir-text-muted);
    font-size: 0.68rem;
    font-weight: 800;
    text-transform: uppercase;
  }

  .source-model-detail {
    display: block;
    color: var(--choir-text-muted);
    font-size: 0.68rem;
  }

  .source-model-switches {
    margin: 0;
    padding-left: 1rem;
    color: var(--choir-text-muted);
    font-size: 0.7rem;
    line-height: 1.3;
  }

  .source-model-policy dd,
  .source-model-error {
    margin: 0;
    min-width: 0;
    color: var(--choir-text-muted);
    font-size: 0.74rem;
    line-height: 1.3;
    overflow-wrap: anywhere;
  }

  .source-structure-evidence {
    display: grid;
    gap: 0.46rem;
  }

  .texture-decision-evidence {
    display: grid;
    gap: 0.46rem;
  }

  .texture-decision-card {
    display: grid;
    gap: 0.38rem;
    min-width: 0;
    border: 1px solid var(--choir-border-strong);
    border-radius: 8px;
    padding: 0.56rem;
    background: rgba(255, 255, 255, 0.045);
  }

  .texture-decision-card > div:first-child {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.38rem;
    min-width: 0;
    color: var(--choir-text-muted);
    font-size: 0.72rem;
  }

  .texture-decision-card strong {
    color: var(--choir-text-primary);
    font-size: 0.82rem;
  }

  .texture-decision-card p {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--choir-text-muted);
    font-size: 0.74rem;
    line-height: 1.34;
  }

  .texture-decision-card .decision-next {
    color: var(--choir-text-primary);
  }

  .decision-refs {
    display: flex;
    flex-wrap: wrap;
    gap: 0.28rem;
    min-width: 0;
  }

  .decision-refs span {
    max-width: 100%;
    border: 1px solid var(--choir-border);
    border-radius: 999px;
    padding: 0.16rem 0.42rem;
    overflow-wrap: anywhere;
    color: var(--choir-text-muted);
    font-size: 0.66rem;
  }

  .source-structure-card {
    display: grid;
    gap: 0.44rem;
    min-width: 0;
    border: 1px solid var(--choir-border-strong);
    border-radius: 8px;
    padding: 0.56rem;
    background: rgba(255, 255, 255, 0.045);
  }

  .source-structure-card > div:first-child {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.38rem;
    min-width: 0;
    color: var(--choir-text-muted);
    font-size: 0.72rem;
  }

  .source-structure-card strong {
    color: var(--choir-text-primary);
    font-size: 0.82rem;
  }

  .source-structure-card dl {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 0.38rem;
    margin: 0;
  }

  .source-structure-card dt {
    margin: 0 0 0.1rem;
    color: var(--choir-text-muted);
    font-size: 0.64rem;
  }

  .source-structure-card dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--choir-text-primary);
    font-size: 0.72rem;
    font-weight: 720;
  }

  .source-table-signatures {
    display: grid;
    gap: 0.26rem;
  }

  .source-table-signatures span {
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--choir-text-muted);
    font-size: 0.68rem;
    line-height: 1.32;
  }

  .source-edit-evidence > div:first-child {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.38rem;
    color: var(--choir-text-muted);
    font-size: 0.72rem;
  }

  .source-edit-evidence strong {
    color: var(--choir-text-primary);
    font-size: 0.82rem;
  }

  .evidence-label {
    color: var(--choir-text-accent);
    font-weight: 760;
    text-transform: uppercase;
    letter-spacing: 0;
  }

  .source-edit-evidence dl {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 0.42rem;
    margin: 0;
  }

  .source-edit-evidence dl div {
    min-width: 0;
  }

  .source-edit-evidence dt {
    margin: 0 0 0.12rem;
    color: var(--choir-text-muted);
    font-size: 0.66rem;
  }

  .source-edit-evidence dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--choir-text-primary);
    font-size: 0.76rem;
    font-weight: 700;
  }

  .source-entity-list {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.42rem;
  }

  .source-entity-chip {
    display: grid;
    gap: 0.16rem;
    min-width: 0;
    border: 1px solid var(--choir-border-strong);
    border-radius: 8px;
    padding: 0.48rem 0.58rem;
    color: var(--choir-text-primary);
    background: var(--choir-state-selected);
    text-align: left;
    cursor: pointer;
  }

  .source-entity-chip strong,
  .source-entity-chip span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .source-entity-chip strong {
    font-size: 0.76rem;
  }

  .source-entity-chip span {
    color: var(--choir-text-muted);
    font-size: 0.66rem;
    font-weight: 720;
    text-transform: uppercase;
  }

  .source-entity-chip .source-evidence-state {
    color: var(--choir-text-accent);
  }

  .source-artifact-heading {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.42rem;
    min-width: 0;
  }

  .source-artifact-heading strong {
    min-width: 0;
    color: var(--choir-text-primary);
    font-size: 0.82rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .source-panel-error {
    flex: 1 1 auto;
    min-width: 0;
    color: var(--choir-status-danger);
    font-size: 0.74rem;
    line-height: 1.35;
  }

  .secondary-action {
    border: 1px solid var(--choir-border-strong);
    background: var(--choir-state-selected);
    color: var(--choir-text-accent);
    cursor: pointer;
    backdrop-filter: blur(10px);
    transition: transform 120ms ease, background 120ms ease, border-color 120ms ease;
  }

  .secondary-action {
    border-radius: 999px;
    padding: 0.62rem 0.84rem;
    font-size: 0.78rem;
    font-weight: 720;
    color: var(--choir-text-accent);
  }

  .secondary-action:hover:enabled {
    transform: translateY(-1px);
    background: var(--choir-state-selected);
    border-color: var(--choir-border-strong);
  }

  .secondary-action:disabled {
    opacity: 0.46;
    cursor: not-allowed;
  }

  @media (max-width: 760px) {
    .secondary-action {
      padding: 0.5rem 0.64rem;
      font-size: 0.72rem;
    }
  }

  /* A slow machine has no glass (app.css): the same tint on a solid ground, so words never lie on the picture or page beneath. */
  :global(:root[data-slow]) .secondary-action {
    background: linear-gradient(var(--choir-state-selected), var(--choir-state-selected)), var(--choir-bg);
  }
</style>
