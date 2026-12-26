<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import SSHKeyPathField from '../common/SSHKeyPathField.vue'
import { formatKeyCheck } from '../../utils/gateway-error'

const props = defineProps({
  form: { type: Object, required: true },
  disabled: { type: Boolean, default: false },
  checking: { type: Boolean, default: false },
  keyCheck: { type: Object, default: null },
  idPrefix: { type: String, default: 'server' },
  label: { type: String, default: '' },
})

const emit = defineEmits(['check-key', 'clear-key-check'])
const { t } = useI18n()

const keyLine = computed(() => {
  const line = formatKeyCheck(props.keyCheck, t)
  if (!line) return null
  return {
    ...line,
    icon: { ok: '✓', warning: '⚠', error: '✕' }[line.tone] || '',
  }
})

const keyIcons = computed(() => keyLine.value?.icon || '')

function setKeySource(next) {
  if (props.disabled) return
  if (next !== 'local' && next !== 'jumper') return
  if (props.form.keySource === next) return
  props.form.keySource = next
  props.form.passphrase = ''
  emit('clear-key-check')
}
</script>

<template>
  <div class="server-key-fields">
    <div v-if="form.authType === 'ssh_key'" class="server-key-block">
      <div class="server-key-head">
        <span class="form-label mb-0">{{ label || t('gateway.privateKey') }}</span>
        <div class="server-key-source" role="group" :aria-label="t('gateway.keySource')">
          <button
            type="button"
            class="server-key-source-btn"
            :aria-pressed="form.keySource !== 'jumper'"
            :disabled="disabled"
            @click="setKeySource('local')"
          >{{ t('gateway.keyLocal') }}</button>
          <button
            type="button"
            class="server-key-source-btn"
            :aria-pressed="form.keySource === 'jumper'"
            :disabled="disabled"
            @click="setKeySource('jumper')"
          >{{ t('gateway.keyJumper') }}</button>
        </div>
      </div>
      <div class="server-key-row" :class="{ 'is-jumper': form.keySource === 'jumper' }">
        <SSHKeyPathField
          :id="`${idPrefix}-key-path`"
          :model-value="form.keyPath"
          :browse="form.keySource !== 'jumper'"
          :disabled="disabled"
          :browse-label="t('gateway.browseLocal')"
          :placeholder="t('app.modals.jumper.keyPathPlaceholder')"
          required
          :described-by="keyLine ? `${idPrefix}-key-status` : undefined"
          :invalid="keyLine?.tone === 'error'"
          @update:model-value="form.keyPath = $event; emit('clear-key-check')"
        />
        <input
          v-if="form.keySource !== 'jumper'"
          v-model="form.passphrase"
          class="server-key-passphrase"
          type="password"
          autocomplete="new-password"
          autocapitalize="none"
          autocorrect="off"
          spellcheck="false"
          :disabled="disabled"
          :placeholder="t('gateway.keyPassphraseOptional')"
          :aria-label="t('gateway.keyPassphraseOptional')"
          @input="emit('clear-key-check')"
        />
        <button
          type="button"
          class="btn btn-sm btn-outline-secondary server-key-verify"
          :disabled="disabled || checking"
          @click="emit('check-key')"
        >
          <span v-if="checking" class="spinner-border spinner-border-sm me-1" aria-hidden="true" />
          {{ t('gateway.keyVerify') }}
        </button>
      </div>
      <div
        v-if="keyLine"
        :id="`${idPrefix}-key-status`"
        class="server-key-status"
        :class="'is-' + keyLine.tone"
        role="status"
        aria-live="polite"
      >
        <span v-if="keyLine.tone === 'pending'" class="spinner-border spinner-border-sm" aria-hidden="true" />
        <span v-else class="server-key-status-icon" aria-hidden="true">{{ keyIcons }}</span>
        <span>{{ keyLine.text }}</span>
      </div>
      <div v-else class="field-note">
        {{ form.keySource === 'jumper' ? t('gateway.keyJumperHintGeneric') : t('gateway.keyLocalSourceHint') }}
      </div>
    </div>
    <details class="server-key-advanced">
      <summary>{{ t('gateway.advanced') }}</summary>
      <div class="form-check form-switch mt-2">
        <input
          :id="`${idPrefix}-bypass-host`"
          v-model="form.bypassHostVerification"
          class="form-check-input"
          type="checkbox"
          :disabled="disabled"
        />
        <label class="form-check-label" :for="`${idPrefix}-bypass-host`">{{ t('app.modals.jumper.bypassHostCheck') }}</label>
      </div>
    </details>
  </div>
</template>

<style scoped>
.server-key-fields { display: grid; gap: 8px; min-width: 0; }
.server-key-block { display: grid; gap: 6px; min-width: 0; }
.server-key-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.server-key-source { display: inline-flex; border: 1px solid var(--lt-border); border-radius: 5px; overflow: hidden; }
.server-key-source-btn { border: 0; background: var(--lt-surface); color: var(--lt-ink); font-size: 12px; padding: 3px 10px; }
.server-key-source-btn + .server-key-source-btn { border-left: 1px solid var(--lt-border); }
.server-key-source-btn[aria-pressed='true'] { background: var(--lt-accent-soft, var(--lt-surface-soft)); font-weight: 600; }
.server-key-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; }
.server-key-row :deep(.ssh-key-path) { flex: 1 1 220px; min-width: 0; }
.server-key-passphrase { flex: 1 1 150px; min-width: 0; height: 32px; padding: 4px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); color: var(--lt-ink); font-size: 13px; }
.server-key-verify {
  flex: 0 0 auto;
  height: 32px;
  padding: 0 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  border-radius: 5px;
  border-color: var(--lt-border);
  background: var(--lt-surface);
  color: var(--lt-ink);
}
.server-key-verify:hover:not(:disabled) {
  border-color: var(--lt-border-strong);
  background: var(--lt-surface-soft);
  color: var(--lt-ink);
}
.server-key-status { display: flex; align-items: center; gap: 6px; font-size: 12px; overflow-wrap: anywhere; }
.server-key-status.is-ok { color: var(--lt-success, #198754); }
.server-key-status.is-warning { color: var(--lt-warning, #b58105); }
.server-key-status.is-error { color: var(--lt-danger, #dc3545); }
.server-key-advanced { font-size: 12px; color: var(--lt-muted); }
.server-key-advanced summary { cursor: pointer; }
</style>
