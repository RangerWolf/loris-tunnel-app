<script setup>
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  toolPermissions: { type: Object, default: null },
  viewTunnelsDefaultPending: { type: Boolean, default: false },
  running: { type: Boolean, default: false },
  loadStatus: { type: String, default: 'ready' },
  savingKey: { type: String, default: '' },
  error: { type: String, default: '' },
  savedRefreshFailed: { type: Boolean, default: false },
})

const emit = defineEmits(['toggle', 'retry-refresh', 'clear-error'])
const { t } = useI18n()
const tr = (key, params) => t('gateway.toolPermissions.' + key, params)

const WRITE_KEYS = new Set(['runTunnels', 'editTunnels', 'manageJumpers'])
const pendingConfirm = ref(null)
const confirmDialogRef = ref(null)
let confirmTriggerEl = null

const hasPermissions = computed(() => Boolean(props.toolPermissions && typeof props.toolPermissions === 'object'))
const isUnknown = computed(() => props.loadStatus === 'error')
const isDisabled = computed(() => !hasPermissions.value || isUnknown.value || Boolean(props.savingKey) || props.savedRefreshFailed)

const groups = computed(() => [
  {
    id: 'tunnels',
    icon: 'bi-diagram-3',
    title: tr('groups.tunnels'),
    items: [
      {
        key: 'viewTunnels',
        label: tr('items.viewTunnels.title'),
        desc: props.viewTunnelsDefaultPending
          ? `${tr('items.viewTunnels.desc')} ${tr('viewTunnelsPendingHint')}`
          : tr('items.viewTunnels.desc'),
      },
      { key: 'runTunnels', label: tr('items.runTunnels.title'), desc: tr('items.runTunnels.desc'), write: true },
      { key: 'editTunnels', label: tr('items.editTunnels.title'), desc: tr('items.editTunnels.desc'), write: true },
    ],
  },
  {
    id: 'providers',
    icon: 'bi-hdd-network',
    title: tr('groups.providers'),
    items: [
      { key: 'viewProviders', label: tr('items.viewProviders.title'), desc: tr('items.viewProviders.desc') },
      { key: 'manageJumpers', label: tr('items.manageJumpers.title'), desc: tr('items.manageJumpers.desc'), write: true },
    ],
  },
  {
    id: 'remote',
    icon: 'bi-terminal',
    title: tr('groups.remote'),
    note: tr('remoteAuthNote'),
    items: [
      { key: 'ssh', label: tr('items.ssh.title'), desc: tr('items.ssh.desc') },
      { key: 'database', label: tr('items.database.title'), desc: tr('items.database.desc') },
    ],
  },
])

function isEnabled(key) {
  return Boolean(props.toolPermissions?.[key])
}

function onSwitchChange(item, event) {
  const current = isEnabled(item.key)
  const next = Boolean(event.target.checked)
  // Keep checkbox synced to authoritative state until backend confirms.
  event.target.checked = current
  if (isDisabled.value || next === current) return
  if (next && WRITE_KEYS.has(item.key)) {
    confirmTriggerEl = event.target
    pendingConfirm.value = item
    nextTick(() => {
      const dlg = confirmDialogRef.value
      if (dlg && !dlg.open) dlg.showModal()
    })
    return
  }
  emit('toggle', { key: item.key, enabled: next })
}

function closeConfirmDialog() {
  const dlg = confirmDialogRef.value
  if (dlg?.open) dlg.close()
  pendingConfirm.value = null
  const trigger = confirmTriggerEl
  confirmTriggerEl = null
  nextTick(() => trigger?.focus?.())
}

function confirmEnableWrite() {
  const item = pendingConfirm.value
  closeConfirmDialog()
  if (!item) return
  emit('toggle', { key: item.key, enabled: true })
}

function cancelConfirm() {
  closeConfirmDialog()
}
</script>

<template>
  <div class="mcp-permissions-panel">
    <p class="mcp-permissions-intro mb-0">{{ tr('banner') }}</p>
    <p v-if="!running && hasPermissions && !isUnknown" class="mcp-permissions-stopped mb-0">{{ tr('stoppedHint') }}</p>

    <div v-if="savedRefreshFailed" class="gateway-error-banner mcp-permissions-alert" role="alert">
      <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
      <div class="gateway-error-banner-body">{{ tr('savedRefreshFailed') }}</div>
      <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" @click="emit('retry-refresh')">{{ t('gateway.retryDefaults') }}</button>
    </div>

    <div v-if="!hasPermissions && !isUnknown" class="gateway-error-banner mcp-permissions-alert" role="alert">
      <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
      <div class="gateway-error-banner-body">{{ tr('unavailable') }}</div>
    </div>

    <div v-if="isUnknown" class="mcp-permissions-unknown" role="status">
      <p class="mb-2">{{ tr('stateUnknown') }}</p>
      <button type="button" class="btn btn-sm btn-outline-danger" @click="emit('retry-refresh')">{{ t('gateway.retryDefaults') }}</button>
    </div>

    <div v-else class="mcp-permissions-groups">
      <section v-for="group in groups" :key="group.id" class="provider-card mcp-perm-group" :data-permission-group="group.id">
        <div class="mcp-perm-group-header">
          <i class="bi mcp-perm-group-icon" :class="group.icon" aria-hidden="true"></i>
          <h3 class="mcp-perm-group-title">{{ group.title }}</h3>
          <span v-if="group.note" class="mcp-perm-group-note">{{ group.note }}</span>
        </div>
        <div class="mcp-perm-list">
          <div v-for="item in group.items" :key="item.key" class="mcp-perm-row" :data-permission-key="item.key">
            <div class="mcp-perm-info">
              <label :for="'mcp-perm-' + item.key" class="mcp-perm-name">{{ item.label }}</label>
              <span :id="'mcp-perm-desc-' + item.key" class="mcp-perm-desc">{{ item.desc }}</span>
            </div>
            <div class="mcp-perm-controls">
              <div class="form-check form-switch m-0">
                <input
                  :id="'mcp-perm-' + item.key"
                  class="form-check-input"
                  type="checkbox"
                  :checked="hasPermissions && isEnabled(item.key)"
                  :disabled="isDisabled"
                  :aria-describedby="'mcp-perm-desc-' + item.key"
                  @change="onSwitchChange(item, $event)"
                >
              </div>
            </div>
          </div>
        </div>
      </section>
    </div>

    <Teleport to="body">
      <dialog
        ref="confirmDialogRef"
        class="dialog-card compact-dialog action-confirm-dialog mcp-perm-confirm-dialog"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="mcp-perm-confirm-title"
        aria-describedby="mcp-perm-confirm-msg"
        @cancel.prevent="cancelConfirm"
        @click.self="cancelConfirm"
      >
        <template v-if="pendingConfirm">
          <div class="dialog-head">
            <h3 id="mcp-perm-confirm-title" class="dialog-title">{{ tr('confirmTitle', { name: pendingConfirm.label }) }}</h3>
          </div>
          <div class="dialog-body">
            <p id="mcp-perm-confirm-msg" class="action-dialog-message mb-2">{{ tr('confirmBody', { name: pendingConfirm.label }) }}</p>
            <p class="small text-body-secondary mb-0">{{ tr('confirmScopeNote') }}</p>
          </div>
          <div class="dialog-footer">
            <button type="button" class="btn btn-outline-secondary" @click="cancelConfirm">{{ t('gateway.cancel') }}</button>
            <button type="button" class="btn btn-primary" data-testid="confirm-enable-permission" @click="confirmEnableWrite">{{ tr('confirmAction') }}</button>
          </div>
        </template>
      </dialog>
    </Teleport>
  </div>
</template>

<style scoped>
.mcp-permissions-panel { display: grid; gap: 10px; }
.mcp-permissions-intro { font-size: 12px; color: var(--lt-muted); line-height: 1.45; }
.mcp-permissions-stopped { font-size: 12px; color: var(--lt-warning-ink); line-height: 1.45; }
.mcp-permissions-alert { margin-bottom: 2px; }
.mcp-permissions-unknown { padding: 16px 14px; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-md); background: var(--lt-surface); color: var(--lt-muted); font-size: 13px; text-align: center; }
.mcp-permissions-groups { display: grid; gap: 12px; }
.mcp-perm-group { padding: 0; background: var(--lt-surface); border: 1px solid var(--lt-border); border-radius: var(--lt-radius-md); overflow: hidden; }
.mcp-perm-group-header { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 10px; padding: 10px 14px; background: var(--lt-surface); border-bottom: 1px solid var(--lt-border); }
.mcp-perm-group-icon { font-size: 13px; color: var(--lt-muted); flex-shrink: 0; }
.mcp-perm-group-title { margin: 0; font-size: 13px; font-weight: 600; color: var(--lt-ink); line-height: 1.35; }
.mcp-perm-group-note { font-size: 12px; color: var(--lt-muted); margin-left: auto; }
.mcp-perm-list { display: grid; }
.mcp-perm-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 9px 14px; background: var(--lt-surface); border-top: 1px solid var(--lt-border); transition: background-color 120ms ease; }
.mcp-perm-row:first-child { border-top: 0; }
.mcp-perm-row:hover { background: var(--lt-surface-soft); }
.mcp-perm-info { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 10px; min-width: 0; flex: 1; }
.mcp-perm-name { font-size: 13px; font-weight: 500; color: var(--lt-ink); margin: 0; cursor: pointer; white-space: nowrap; }
.mcp-perm-desc { font-size: 12px; color: var(--lt-muted); line-height: 1.4; overflow-wrap: anywhere; }
.mcp-perm-controls { display: flex; align-items: center; gap: 10px; flex-shrink: 0; }
.mcp-perm-controls .form-switch { flex-shrink: 0; }
.mcp-perm-confirm-dialog { padding: 0; border: 1px solid var(--lt-border); background: var(--lt-surface); color: var(--lt-ink); }
.mcp-perm-confirm-dialog:not([open]) { display: none; }
.mcp-perm-confirm-dialog::backdrop { background: var(--lt-overlay-bg); }
</style>
