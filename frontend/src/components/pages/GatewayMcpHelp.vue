<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  DEFAULT_GUIDE_TASK_ID,
  MCP_GUIDE_GROUPS,
  buildSkillReference,
  getGuideTask,
  getTaskTools,
} from '../../utils/mcp-guide'
import { writeTextToClipboard } from '../../utils/clipboard'

const { t, locale } = useI18n()
const tr = (key, params) => t('gateway.guide.' + key, params)

const dialog = ref(null)
const triggerBtn = ref(null)
const selectedTaskId = ref(DEFAULT_GUIDE_TASK_ID)
const copyState = ref('idle') // 'idle' | 'copied' | 'error'
const previewOpen = ref(false)
let copyTimer = null

const selectedTask = computed(() => getGuideTask(selectedTaskId.value))
const taskTools = computed(() => getTaskTools(selectedTaskId.value))
const skillRef = computed(() => buildSkillReference(selectedTaskId.value, t))

function clearCopyFeedback() {
  copyState.value = 'idle'
  if (copyTimer !== null) {
    window.clearTimeout(copyTimer)
    copyTimer = null
  }
}

watch([selectedTaskId, locale], () => {
  clearCopyFeedback()
})

function openDialog() {
  clearCopyFeedback()
  previewOpen.value = false
  if (dialog.value && !dialog.value.open) {
    dialog.value.showModal()
  }
}

function closeDialog() {
  clearCopyFeedback()
  if (dialog.value?.open) {
    dialog.value.close()
  }
  nextTick(() => triggerBtn.value?.focus?.())
}

function selectTask(taskId) {
  selectedTaskId.value = taskId
  previewOpen.value = false
}

async function copySkillReference() {
  if (!skillRef.value.ok) return
  clearCopyFeedback()
  const ok = await writeTextToClipboard(skillRef.value.markdown)
  if (ok) {
    copyState.value = 'copied'
    copyTimer = window.setTimeout(() => {
      copyState.value = 'idle'
      copyTimer = null
    }, 1800)
  } else {
    copyState.value = 'error'
    previewOpen.value = true
  }
}
</script>

<template>
  <button
    ref="triggerBtn"
    type="button"
    class="btn btn-sm btn-outline-secondary mcp-guide-trigger"
    data-testid="mcp-guide-trigger"
    aria-haspopup="dialog"
    @click="openDialog"
  >
    <i class="bi bi-book me-1" aria-hidden="true"></i>{{ tr('button') }}
  </button>

  <Teleport to="body">
    <dialog
      ref="dialog"
      class="visual-page lt-card compact-dialog mcp-guide-dialog"
      aria-labelledby="mcp-guide-title"
      @cancel.prevent="closeDialog"
      @click.self="closeDialog"
    >
      <div class="dialog-head mcp-guide-head">
        <div>
          <h2 id="mcp-guide-title" class="dialog-title mb-0">{{ tr('title') }}</h2>
          <p class="mcp-guide-subtitle mb-0">{{ tr('subtitle') }}</p>
        </div>
        <button type="button" class="btn-close" :aria-label="t('app.common.close')" @click="closeDialog"></button>
      </div>

      <div class="mcp-guide-layout">
        <nav class="mcp-guide-nav" :aria-label="tr('taskNavLabel')">
          <div v-for="group in MCP_GUIDE_GROUPS" :key="group.id" class="mcp-guide-group">
            <div class="mcp-guide-group-title">{{ tr('groups.' + group.id) }}</div>
            <button
              v-for="taskId in group.tasks"
              :key="taskId"
              type="button"
              class="mcp-guide-task-btn"
              :class="{ active: selectedTaskId === taskId }"
              :aria-current="selectedTaskId === taskId ? 'true' : undefined"
              :data-guide-task="taskId"
              @click="selectTask(taskId)"
            >
              <span>{{ tr('tasks.' + taskId + '.title') }}</span>
            </button>
          </div>
        </nav>

        <div v-if="selectedTask" class="mcp-guide-content">
          <div class="mcp-guide-task-head">
            <h3 class="mcp-guide-task-title">{{ tr('tasks.' + selectedTask.id + '.title') }}</h3>
            <button
              type="button"
              class="btn btn-sm btn-primary flex-shrink-0"
              data-testid="copy-skill-ref"
              :disabled="!skillRef.ok"
              @click="copySkillReference"
            >
              <i class="bi me-1" :class="copyState === 'copied' ? 'bi-check-lg' : 'bi-copy'" aria-hidden="true"></i>
              {{ copyState === 'copied' ? tr('copied') : tr('copyButton') }}
            </button>
          </div>

          <div v-if="copyState === 'error'" class="mcp-guide-copy-error" role="alert">
            {{ tr('copyFailed') }}
          </div>

          <p class="mcp-guide-task-summary mb-2">{{ tr('tasks.' + selectedTask.id + '.summary') }}</p>
          <p class="mcp-guide-task-prereq mb-3">{{ tr('tasks.' + selectedTask.id + '.prereq') }}</p>

          <ol class="mcp-guide-steps">
            <li v-for="(step, idx) in selectedTask.steps" :key="step.tool + '-' + idx" class="mcp-guide-step">
              <div class="mcp-guide-step-head">
                <code class="mcp-guide-tool-name">{{ step.tool }}</code>
                <span v-if="step.optional" class="mcp-guide-tag">{{ tr('optional') }}</span>
                <span v-if="step.confirmBefore" class="mcp-guide-tag is-confirm">{{ tr('confirmTag') }}</span>
              </div>
              <div class="mcp-guide-step-desc">{{ tr('tasks.' + selectedTask.id + '.steps.' + step.tool) }}</div>
            </li>
          </ol>

          <div class="mcp-guide-details-list">
            <details v-for="tool in taskTools" :key="tool.name" class="mcp-guide-details" :data-guide-tool="tool.name">
              <summary class="mcp-guide-summary">
                <code>{{ tool.name }}</code>
                <span class="mcp-guide-summary-hint">{{ tr('paramDetailsLabel') }}</span>
              </summary>
              <div class="mcp-guide-tool-body">
                <div v-if="tool.params.length" class="mcp-guide-param-table-wrap">
                  <table class="mcp-guide-param-table">
                    <thead>
                      <tr>
                        <th>{{ tr('paramName') }}</th>
                        <th>{{ tr('paramType') }}</th>
                        <th>{{ tr('paramRequired') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="param in tool.params" :key="param.name">
                        <td><code>{{ param.name }}</code></td>
                        <td>{{ param.type }}</td>
                        <td>{{ param.required ? tr('requiredYes') : (param.conditional ? tr('requiredConditional') : tr('requiredNo')) }}</td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <p v-else class="small text-body-secondary mb-2">{{ tr('noParams') }}</p>

                <div class="mcp-guide-block-label">{{ tr('exampleLabel') }}</div>
                <pre class="mcp-guide-code"><code>{{ JSON.stringify(tool.example, null, 2) }}</code></pre>

                <div class="mcp-guide-block-label">{{ tr('returnsLabel') }}</div>
                <div class="mcp-guide-returns">
                  <code v-for="field in tool.returns" :key="field">{{ field }}</code>
                </div>
              </div>
            </details>

            <details class="mcp-guide-details" :open="previewOpen" data-testid="skill-preview-details" @toggle="previewOpen = $event.target.open">
              <summary class="mcp-guide-summary">
                <span>{{ tr('previewToggle') }}</span>
              </summary>
              <div class="mcp-guide-tool-body">
                <pre v-if="skillRef.ok" class="mcp-guide-code mcp-guide-markdown" data-testid="skill-preview-text"><code>{{ skillRef.markdown }}</code></pre>
                <div v-else class="mcp-guide-copy-error" role="alert">{{ tr('referenceInvalid') }}</div>
              </div>
            </details>
          </div>

          <p class="mcp-guide-footer-note mb-0">
            <i class="bi bi-shield-check me-1" aria-hidden="true"></i>{{ tr('noSecretsNote') }}
          </p>
        </div>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.mcp-guide-trigger { display: inline-flex; align-items: center; white-space: nowrap; flex-shrink: 0; font-size: 12px; padding: 3px 10px; }
.mcp-guide-dialog { padding: 0; width: min(860px, calc(100vw - 32px)); height: min(620px, calc(100vh - 32px)); border: 1px solid var(--lt-border); background: var(--lt-surface); color: var(--lt-ink); overflow: hidden; }
.mcp-guide-dialog:not([open]) { display: none; }
.mcp-guide-dialog[open] { display: flex; flex-direction: column; }
.mcp-guide-dialog::backdrop { background: var(--lt-overlay-bg); }
.mcp-guide-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; padding: 12px 16px; border-bottom: 1px solid var(--lt-border); background: var(--lt-surface); }
.mcp-guide-subtitle { margin-top: 2px; font-size: 12px; color: var(--lt-muted); }
.mcp-guide-head .btn-close { font-size: 12px; margin-top: 2px; }
.mcp-guide-head .btn-close:focus:not(:focus-visible) { box-shadow: none; }
.mcp-guide-layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); flex: 1; min-height: 0; overflow: hidden; }
.mcp-guide-nav { border-right: 1px solid var(--lt-border); background: var(--lt-surface-soft); padding: 8px 8px 12px; overflow-y: auto; display: flex; flex-direction: column; }
.mcp-guide-group { display: grid; gap: 2px; }
.mcp-guide-group + .mcp-guide-group { margin-top: 16px; }
.mcp-guide-group-title { display: flex; align-items: center; height: 24px; padding: 0 8px; font-size: 11px; font-weight: 600; letter-spacing: 0.5px; color: var(--lt-subtle-ink, #858E99); user-select: none; }
.mcp-guide-task-btn { display: flex; align-items: center; justify-content: space-between; width: 100%; min-height: 32px; text-align: left; padding: 6px 10px 6px 20px; border: 0; border-radius: 6px; background: transparent; color: var(--lt-ink); font-size: 13px; font-weight: 400; line-height: 1.35; cursor: pointer; }
.mcp-guide-task-btn:hover { background: var(--lt-hover-bg, rgba(15, 23, 42, 0.05)); }
.mcp-guide-task-btn.active { background: var(--lt-accent-active); color: var(--lt-accent-ink); font-weight: 500; }
.mcp-guide-task-btn:focus-visible { outline: 2px solid var(--lt-accent-ink); outline-offset: -2px; }
.mcp-guide-content { padding: 14px 18px; overflow-y: auto; min-width: 0; display: flex; flex-direction: column; gap: 6px; }
.mcp-guide-task-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 4px; }
.mcp-guide-task-title { margin: 0; font-size: 15px; font-weight: 600; color: var(--lt-ink); }
.mcp-guide-task-summary { font-size: 13px; color: var(--lt-ink); line-height: 1.5; }
.mcp-guide-task-prereq { font-size: 12px; color: var(--lt-muted); line-height: 1.5; padding: 6px 10px; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-sm, 4px); background: var(--lt-surface-soft); }
.mcp-guide-copy-error { padding: 6px 10px; border: 1px solid var(--lt-danger-border); border-radius: var(--lt-radius-sm, 4px); background: var(--lt-danger-bg); color: var(--lt-danger-ink); font-size: 12px; }
.mcp-guide-steps { margin: 0 0 8px; padding-left: 18px; display: grid; gap: 8px; }
.mcp-guide-step { font-size: 12.5px; line-height: 1.5; }
.mcp-guide-step-head { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; margin-bottom: 2px; }
.mcp-guide-tool-name { padding: 1px 6px; border-radius: var(--lt-radius-sm, 4px); background: var(--lt-surface-soft); color: var(--lt-ink); font-size: 12px; }
.mcp-guide-tag { padding: 0 5px; border: 1px solid var(--lt-border); border-radius: 4px; font-size: 11px; color: var(--lt-muted); background: var(--lt-surface); }
.mcp-guide-tag.is-confirm { border-color: var(--lt-warning-border); background: var(--lt-warning-bg); color: var(--lt-warning-ink); }
.mcp-guide-step-desc { color: var(--lt-muted); }
.mcp-guide-details-list { display: grid; gap: 6px; margin-bottom: 8px; }
.mcp-guide-details { border: 1px solid var(--lt-border); border-radius: var(--lt-radius-sm, 4px); background: var(--lt-surface); overflow: hidden; }
.mcp-guide-summary { display: flex; align-items: center; gap: 8px; padding: 7px 10px; cursor: pointer; font-size: 12px; color: var(--lt-ink); background: var(--lt-surface-soft); user-select: none; }
.mcp-guide-summary-hint { color: var(--lt-muted); font-size: 11.5px; }
.mcp-guide-tool-body { padding: 10px; border-top: 1px solid var(--lt-border); display: grid; gap: 8px; }
.mcp-guide-param-table-wrap { overflow-x: auto; }
.mcp-guide-param-table { width: 100%; border-collapse: collapse; font-size: 12px; }
.mcp-guide-param-table th, .mcp-guide-param-table td { padding: 4px 8px; border-bottom: 1px solid var(--lt-border); text-align: left; }
.mcp-guide-param-table th { color: var(--lt-muted); font-weight: 500; }
.mcp-guide-block-label { font-size: 11.5px; font-weight: 600; color: var(--lt-muted); }
.mcp-guide-code { margin: 0; padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-sm, 4px); background: var(--lt-surface-soft); color: var(--lt-ink); font-size: 11.5px; line-height: 1.45; overflow-x: auto; }
.mcp-guide-markdown { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 220px; overflow-y: auto; }
.mcp-guide-returns { display: flex; flex-wrap: wrap; gap: 4px 6px; }
.mcp-guide-returns code { padding: 1px 5px; border-radius: var(--lt-radius-sm, 4px); background: var(--lt-surface-soft); color: var(--lt-ink); font-size: 11.5px; }
.mcp-guide-footer-note { margin-top: auto; padding-top: 6px; font-size: 11.5px; color: var(--lt-muted); }
@media (max-width: 720px) {
  .mcp-guide-layout { grid-template-columns: minmax(0, 1fr); grid-template-rows: auto minmax(0, 1fr); }
  .mcp-guide-nav { border-right: 0; border-bottom: 1px solid var(--lt-border); max-height: 160px; }
}
</style>
