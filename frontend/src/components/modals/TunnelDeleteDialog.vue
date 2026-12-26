<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { resourceTargetSummary, resourceTypeKey } from '../../utils/gateway-resources'

const props = defineProps({
  show: { type: Boolean, default: false },
  tunnel: { type: Object, default: null },
  resources: { type: Array, default: () => [] },
  busy: { type: Boolean, default: false },
  results: { type: Array, default: () => [] },
  error: { type: String, default: '' },
})

const emit = defineEmits(['close', 'confirm'])
const { t } = useI18n()

const selected = ref([])

watch(
  () => [props.show, props.tunnel?.id, props.resources.map((item) => item?.id).join(',')],
  ([show]) => {
    if (!show) return
    selected.value = props.resources.map((item) => String(item.id))
  },
  { immediate: true },
)

function toggle(id) {
  if (props.busy) return
  const key = String(id)
  selected.value = selected.value.includes(key)
    ? selected.value.filter((item) => item !== key)
    : [...selected.value, key]
}

function isSelected(id) {
  return selected.value.includes(String(id))
}

const allSelected = computed(() => props.resources.length > 0 &&
  props.resources.every((item) => isSelected(item.id)))
const someUnchecked = computed(() => props.resources.length > 0 &&
  props.resources.some((item) => !isSelected(item.id)))

const resultById = computed(() => {
  const map = new Map()
  for (const item of props.results || []) map.set(String(item.id), item)
  return map
})

function resultFor(resource) {
  return resultById.value.get(String(resource.id)) || null
}

function targetText(resource) {
  const summary = resourceTargetSummary(resource)
  if (summary.dynamic) {
    return t('app.modals.tunnel.targetDynamic')
  }
  return summary.address || '—'
}

function typeText(resource) {
  const key = resourceTypeKey(resource)
  if (key === 'server') return t('app.tunnels.agent.serverGroup')
  return key
}

function confirm() {
  if (props.busy) return
  emit('confirm', [...selected.value])
}

function requestClose() {
  if (props.busy) return
  emit('close')
}
</script>

<template>
  <div v-if="show && tunnel" class="overlay" @keydown.esc.stop="requestClose">
    <div class="dialog-card compact-dialog tunnel-delete-dialog" role="dialog" aria-modal="true" aria-labelledby="tunnel-delete-title">
      <div class="dialog-head">
        <h3 id="tunnel-delete-title" class="dialog-title">{{ $t('app.batchAdd.deleteTitle', { name: tunnel.name }) }}</h3>
      </div>
      <div class="tunnel-delete-body">
        <template v-if="resources.length">
          <p class="tunnel-delete-message">{{ $t('app.batchAdd.deleteAssociations', { count: resources.length }) }}</p>
          <div class="tunnel-delete-list">
            <div v-for="resource in resources" :key="resource.id" class="tunnel-delete-item" :class="{ 'is-unchecked': !isSelected(resource.id) }">
              <label class="tunnel-delete-check">
                <input
                  type="checkbox"
                  :checked="isSelected(resource.id)"
                  :disabled="busy"
                  @change="toggle(resource.id)"
                />
                <span class="tunnel-delete-main">
                  <span class="provider-name">{{ resource.name }}</span>
                  <span class="tunnel-delete-meta">{{ typeText(resource) }} · {{ targetText(resource) }} · {{ resource.username || '—' }}</span>
                </span>
              </label>
              <span v-if="resultFor(resource)" class="tunnel-delete-result" :class="resultFor(resource).ok ? 'is-ok' : 'is-error'" role="status">
                <template v-if="resultFor(resource).ok">✓ {{ $t('app.batchAdd.deleteItemRemoved') }}</template>
                <template v-else>✕ {{ resultFor(resource).error || $t('app.providers.loadFailed') }}</template>
              </span>
            </div>
          </div>
          <div v-if="results.length" class="tunnel-delete-results" role="status" aria-live="polite">
            <div class="tunnel-delete-results-title">{{ $t('app.batchAdd.deleteResults') }}</div>
            <ul class="tunnel-delete-results-list">
              <li v-for="item in results" :key="`result-${item.id}`" :class="item.ok ? 'is-ok' : 'is-error'">
                <span class="tunnel-delete-results-name">{{ item.name || item.id }}</span>
                <span class="tunnel-delete-results-text">
                  {{ item.ok ? $t('app.batchAdd.deleteItemRemoved') : (item.error || $t('app.providers.loadFailed')) }}
                </span>
              </li>
            </ul>
          </div>
          <p v-if="someUnchecked" class="field-note tunnel-delete-note">{{ $t('app.batchAdd.deleteUncheckedHint') }}</p>
          <p v-else class="field-note tunnel-delete-note">{{ $t('app.batchAdd.deleteHint') }}</p>
        </template>
        <p v-else class="tunnel-delete-message">{{ $t('app.confirmations.deleteTunnel', { name: tunnel.name }) }}</p>
        <div v-if="error" class="form-error" role="alert">{{ error }}</div>
      </div>
      <div class="tunnel-delete-footer">
        <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="requestClose">{{ $t('app.common.cancel') }}</button>
        <button
          type="button"
          class="btn btn-danger btn-sm"
          :disabled="busy || (resources.length > 0 && selected.length === 0)"
          @click="confirm"
        >
          {{ busy ? $t('app.batchAdd.deleting') : (resources.length ? $t('app.batchAdd.deleteConfirm') : $t('app.common.delete')) }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tunnel-delete-dialog { width: min(540px, calc(100vw - 32px)); max-height: min(640px, calc(100vh - 32px)); display: flex; flex-direction: column; overflow: hidden; padding: 0; }
.tunnel-delete-dialog .dialog-head { flex: none; padding: 14px 18px 10px; border-bottom: 1px solid var(--lt-border); }
.tunnel-delete-dialog .dialog-title { margin: 0; font-size: 15px; font-weight: 700; overflow-wrap: anywhere; }
.tunnel-delete-body { flex: 1 1 auto; min-height: 0; overflow-y: auto; padding: 12px 18px; display: grid; gap: 8px; align-content: start; }
.tunnel-delete-message { margin: 0; font-size: 13px; color: var(--lt-ink); }
.tunnel-delete-list { display: grid; gap: 6px; }
.tunnel-delete-item { display: grid; gap: 4px; padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); }
.tunnel-delete-item.is-unchecked { background: var(--lt-surface-soft); }
.tunnel-delete-check { display: flex; align-items: flex-start; gap: 8px; margin: 0; cursor: pointer; }
.tunnel-delete-check input { margin-top: 2px; flex: none; }
.tunnel-delete-main { display: grid; gap: 2px; min-width: 0; }
.tunnel-delete-meta { color: var(--lt-muted); font-size: 12px; overflow-wrap: anywhere; }
.tunnel-delete-result { font-size: 12px; overflow-wrap: anywhere; padding-left: 22px; }
.tunnel-delete-result.is-ok { color: var(--lt-positive-ink); }
.tunnel-delete-result.is-error { color: var(--lt-danger-ink); }
.tunnel-delete-note { margin: 0; }
.tunnel-delete-results { display: grid; gap: 4px; padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); font-size: 12px; }
.tunnel-delete-results-title { font-weight: 600; color: var(--lt-ink); }
.tunnel-delete-results-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 3px; }
.tunnel-delete-results-list li { display: flex; flex-wrap: wrap; gap: 6px; min-width: 0; }
.tunnel-delete-results-list li.is-ok .tunnel-delete-results-text { color: var(--lt-positive-ink); }
.tunnel-delete-results-list li.is-error .tunnel-delete-results-text { color: var(--lt-danger-ink); }
.tunnel-delete-results-name { color: var(--lt-ink); font-weight: 500; overflow-wrap: anywhere; }
.tunnel-delete-results-text { overflow-wrap: anywhere; }
.tunnel-delete-footer { flex: none; display: flex; justify-content: flex-end; gap: 8px; padding: 10px 18px; border-top: 1px solid var(--lt-border); background: var(--lt-surface); }
</style>
