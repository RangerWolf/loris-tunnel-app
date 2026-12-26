<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  gatewayPolicyName,
  isDynamicResource,
  resourceTargetSummary,
} from '../../utils/gateway-resources'

const props = defineProps({
  show: { type: Boolean, default: false },
  jumperName: { type: String, default: '' },
  customTitle: { type: String, default: '' },
  emptyText: { type: String, default: '' },
  titleId: { type: String, default: 'allowed-resources-title' },
  resources: { type: Array, default: () => [] },
  policies: { type: Array, default: () => [] },
  busyIds: { type: Object, default: () => new Set() },
  rowErrors: { type: Object, default: () => ({}) },
  formatError: { type: Function, default: null },
})

const emit = defineEmits(['close', 'deny', 'edit-resource'])
const { t } = useI18n()

const title = computed(() => props.customTitle || t('app.providers.resources.allowedTitle', { name: props.jumperName || '—' }))

function isBusy(id) {
  const set = props.busyIds
  return set instanceof Set ? set.has(String(id)) : Boolean(set?.[String(id)])
}

function rowError(id) {
  const raw = props.rowErrors?.[String(id)] || ''
  if (!raw) return ''
  return typeof props.formatError === 'function' ? props.formatError(raw) : raw
}

function typeLabel(resource) {
  if (resource?.type === 'ssh') return t('gateway.server')
  const engine = resource?.type ? resource.type : 'database'
  const label = { mysql: 'MySQL', postgres: 'PostgreSQL', clickhouse: 'ClickHouse', doris: 'Doris', redis: 'Redis', elasticsearch: 'Elasticsearch', mongodb: 'MongoDB' }[engine] || engine
  return `${t('gateway.database')} · ${label}`
}

function targetLabel(resource) {
  const summary = resourceTargetSummary(resource)
  if (summary.dynamic) {
    const scope = summary.scope === 'any'
      ? t('app.tunnels.agent.scopeAny')
      : t('app.tunnels.agent.scopeWhitelist', { ranges: summary.scope || '—' })
    return `${t('app.tunnels.agent.targetDynamic')}${summary.port ? ' :' + summary.port : ''} · ${scope}`
  }
  return summary.address || (summary.host ? `${summary.host}${summary.port ? ':' + summary.port : ''}` : '—')
}

function accountLabel(resource) {
  return String(resource?.username || '').trim() || '—'
}

function policyLabel(resource) {
  return gatewayPolicyName(props.policies, resource?.policyId) || '—'
}

function close() {
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <div v-if="show" class="overlay allowed-resources-overlay" @keydown.esc.stop="close">
      <div class="dialog-card compact-dialog allowed-resources-dialog" role="dialog" aria-modal="true" :aria-labelledby="titleId">
        <div class="dialog-head">
          <h3 :id="titleId" class="dialog-title">{{ title }}</h3>
          <button type="button" class="btn btn-sm btn-link allowed-resources-close" :aria-label="t('app.common.close')" @click="close">
            <i class="bi bi-x-lg" aria-hidden="true" />
          </button>
        </div>
        <div class="dialog-body allowed-resources-body">
          <p v-if="!resources.length" class="allowed-resources-empty">{{ emptyText || t('app.providers.resources.agentAllowedEmpty') }}</p>
          <ul v-else class="allowed-resources-list">
            <li v-for="resource in resources" :key="resource.id" class="allowed-resource-item">
              <div class="allowed-resource-main">
                <div class="allowed-resource-name">
                  <span class="provider-name">{{ resource.name }}</span>
                  <span class="allowed-resource-type">{{ typeLabel(resource) }}</span>
                </div>
                <div class="allowed-resource-meta">
                  <span :title="targetLabel(resource)">{{ targetLabel(resource) }}</span>
                  <span>{{ t('app.tunnels.agent.account') }}：{{ accountLabel(resource) }}</span>
                  <span>{{ t('app.tunnels.agent.policy') }}：{{ policyLabel(resource) }}</span>
                </div>
                <div v-if="rowError(resource.id)" class="allowed-resource-error" role="alert">{{ rowError(resource.id) }}</div>
              </div>
              <div class="allowed-resource-actions">
                <button
                  type="button"
                  class="btn btn-sm btn-outline-secondary"
                  :disabled="isBusy(resource.id)"
                  @click="emit('edit-resource', resource)"
                >
                  {{ t('app.tunnels.agent.edit') }}
                </button>
                <button
                  type="button"
                  class="btn btn-sm btn-outline-danger"
                  :disabled="isBusy(resource.id)"
                  @click="emit('deny', resource)"
                >
                  <span v-if="isBusy(resource.id)" class="spinner-border spinner-border-sm me-1" aria-hidden="true" />
                  {{ t('app.tunnels.agent.deny') }}
                </button>
              </div>
            </li>
          </ul>
        </div>
        <div class="dialog-footer allowed-resources-footer">
          <button type="button" class="btn btn-outline-secondary" @click="close">{{ t('app.common.close') }}</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.allowed-resources-overlay { z-index: 1150; }
.allowed-resources-dialog { width: min(640px, calc(100vw - 32px)); max-height: min(640px, calc(100vh - 32px)); display: flex; flex-direction: column; overflow: hidden; }
.allowed-resources-dialog .dialog-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.allowed-resources-close { padding: 0 4px; color: var(--lt-muted); }
.allowed-resources-body { overflow-y: auto; min-height: 0; padding: 0 16px 12px; }
.allowed-resources-empty { margin: 0; padding: 18px 0; color: var(--lt-muted); font-size: 13px; text-align: center; }
.allowed-resources-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; }
.allowed-resource-item { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; padding: 10px 12px; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-md); background: var(--lt-surface); }
.allowed-resource-main { min-width: 0; display: grid; gap: 3px; }
.allowed-resource-name { display: flex; align-items: baseline; flex-wrap: wrap; gap: 8px; min-width: 0; }
.allowed-resource-type { color: var(--lt-muted); font-size: 12px; }
.allowed-resource-meta { display: flex; flex-wrap: wrap; gap: 4px 12px; color: var(--lt-muted); font-size: 12px; line-height: 18px; overflow-wrap: anywhere; }
.allowed-resource-error { color: var(--lt-danger-ink); font-size: 12px; line-height: 18px; overflow-wrap: anywhere; }
.allowed-resource-actions { flex: none; display: flex; align-items: center; gap: 6px; }
.allowed-resources-footer { display: flex; justify-content: flex-end; }
</style>
