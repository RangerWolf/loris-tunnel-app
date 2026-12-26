<script setup>
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import BootstrapSelect from '../common/BootstrapSelect.vue'
import IconActionButton from '../common/IconActionButton.vue'
import { agentUsernameRequired } from '../../utils/gateway-agent-draft'

const props = defineProps({
  form: { type: Object, required: true },
  policies: { type: Array, default: () => [] },
  testState: { type: Object, default: () => ({ status: 'idle', message: '' }) },
  cliState: { type: Object, default: () => ({ status: 'idle', version: '', message: '' }) },
  revealedPassword: { type: String, default: '' },
  revealingPassword: { type: Boolean, default: false },
  revealPasswordError: { type: String, default: '' },
  inlineJumperPending: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  hideTest: { type: Boolean, default: false },
})

const emit = defineEmits(['test', 'detect-cli', 'reveal-password', 'hide-password'])
const { t } = useI18n()
const id = useId()
const advanced = ref(null)
const showTypedPassword = ref(false)

function hideTypedPassword() {
  showTypedPassword.value = false
}

onMounted(() => {
  if (typeof window !== 'undefined') window.addEventListener('blur', hideTypedPassword)
})
onBeforeUnmount(() => {
  if (typeof window !== 'undefined') window.removeEventListener('blur', hideTypedPassword)
})

const hasSavedPasswordActive = computed(() =>
  Boolean(props.form?.hasSavedPassword && !props.form?.password && !props.form?.clearPassword),
)
const passwordVisible = computed(() =>
  props.form?.password ? showTypedPassword.value : Boolean(props.revealedPassword),
)
const displayedPasswordValue = computed(() => {
  if (props.form?.password) return props.form.password
  if (hasSavedPasswordActive.value && props.revealedPassword) return props.revealedPassword
  return ''
})

function onPasswordInput(event) {
  const next = String(event.target.value || '')
  if (props.revealedPassword) emit('hide-password')
  props.form.password = next
  if (next) props.form.clearPassword = false
}

function togglePasswordVisibility() {
  if (props.form?.password) {
    showTypedPassword.value = !showTypedPassword.value
    return
  }
  if (!hasSavedPasswordActive.value) return
  if (props.revealedPassword) emit('hide-password')
  else emit('reveal-password')
}

function clearSavedPassword() {
  if (props.revealedPassword) emit('hide-password')
  props.form.password = ''
  props.form.clearPassword = true
}

function restoreSavedPassword() {
  props.form.password = ''
  props.form.clearPassword = false
}

function revealAdvancedSettings() {
  if (advanced.value) advanced.value.open = true
}

const engineOptions = computed(() => [
  { value: '', label: t('app.modals.tunnel.agentEngineAuto') },
  { value: 'mysql', label: 'MySQL' },
  { value: 'postgres', label: 'PostgreSQL' },
  { value: 'clickhouse', label: 'ClickHouse' },
  { value: 'doris', label: 'Doris' },
  { value: 'redis', label: 'Redis' },
  { value: 'elasticsearch', label: 'Elasticsearch' },
  { value: 'mongodb', label: 'MongoDB' },
])

const sqlPolicies = computed(() => (props.policies || []).filter((policy) => policy?.type === 'sql'))
const usernameRequired = computed(() => agentUsernameRequired(props.form?.type))
const policyOptions = computed(() => sqlPolicies.value.map((policy) => ({ value: policy.id, label: policy.name })))

function policyLabel(resource) {
  return gatewayPolicyName(props.policies || [], resource?.policyId) || '—'
}

function resourceStateKey(resource) {
  const state = resourceAgentState(resource)
  return state === 'none' ? 'unverified' : state
}

function resourceStateText(resource) {
  return t(`app.tunnels.agent.${resourceStateKey(resource)}`)
}

function resourceDotClass(resource) {
  return {
    allowed: 'running',
    denied: 'stopped',
    unverified: 'busy',
    problem: 'error',
  }[resourceStateKey(resource)] || ''
}

function cliText() {
  const state = props.cliState || {}
  if (state.status === 'checking') return t('gateway.checking')
  if (state.status === 'ready') return state.version ? `${t('app.modals.tunnel.agentClient')}：${state.version}` : t('app.modals.tunnel.agentClient')
  if (state.status === 'missing') return t('gateway.cliNotInstalled')
  if (state.status === 'error') return state.message || t('gateway.cliConnectionFailed')
  return ''
}

function testDisabled() {
  return props.disabled || props.inlineJumperPending || props.testState?.status === 'testing'
}
</script>

<template>
  <div class="agent-access-fields">
    <div class="agent-fields-grid">
      <div class="agent-field">
        <label :for="`${id}-engine`" class="form-label">{{ t('app.modals.tunnel.agentEngine') }}</label>
        <BootstrapSelect v-model="form.type" :id="`${id}-engine`" :disabled="disabled" :options="engineOptions" />
      </div>
      <label class="agent-field">
        <span class="form-label">{{ t('app.modals.tunnel.agentUsername') }}</span>
        <input
          v-model="form.username"
          class="form-control"
          type="text"
          autocapitalize="none"
          autocorrect="off"
          spellcheck="false"
          :disabled="disabled"
          :required="usernameRequired"
        />
      </label>
      <div class="agent-field">
        <label :for="`${id}-password`" class="form-label">{{ t('app.modals.tunnel.agentPassword') }}</label>
        <div class="agent-password-wrap">
          <input
            :id="`${id}-password`"
            class="form-control"
            :class="{ 'has-eye': hasSavedPasswordActive || Boolean(form.password) }"
            :value="displayedPasswordValue"
            :type="passwordVisible ? 'text' : 'password'"
            :placeholder="hasSavedPasswordActive ? '••••••••••••' : ''"
            autocomplete="new-password"
            autocapitalize="none"
            autocorrect="off"
            spellcheck="false"
            :disabled="disabled"
            @input="onPasswordInput"
          />
          <IconActionButton
            v-if="hasSavedPasswordActive || Boolean(form.password)"
            button-class="btn-link agent-password-eye"
            :title="t(passwordVisible ? 'secret.hide' : 'secret.show')"
            :aria-label="t(passwordVisible ? 'secret.hide' : 'secret.show')"
            :aria-pressed="passwordVisible"
            :icon-class="passwordVisible ? 'bi-eye-slash' : 'bi-eye'"
            :disabled="disabled || revealingPassword"
            @click="togglePasswordVisibility"
          />
        </div>
        <div v-if="revealPasswordError" class="field-note text-danger mt-1" role="alert">{{ revealPasswordError }}</div>
        <div v-else-if="hasSavedPasswordActive" class="agent-password-meta mt-1">
          <span class="field-note">{{ t('app.modals.tunnel.agentPasswordSavedHint') }}</span>
          <button type="button" class="btn btn-link btn-sm p-0 agent-password-clear-btn" :disabled="disabled" @click="clearSavedPassword">{{ t('app.modals.tunnel.agentPasswordClear') }}</button>
        </div>
        <div v-else-if="form.hasSavedPassword && form.clearPassword && !form.password" class="agent-password-meta mt-1">
          <span class="field-note">{{ t('app.modals.tunnel.agentPasswordClearedHint') }}</span>
          <button type="button" class="btn btn-link btn-sm p-0 agent-password-clear-btn" :disabled="disabled" @click="restoreSavedPassword">{{ t('app.modals.tunnel.agentPasswordKeep') }}</button>
        </div>
      </div>
      <label class="agent-field">
        <span class="form-label">{{ t('app.modals.tunnel.agentDefaultDb') }}</span>
        <input
          v-model="form.database"
          class="form-control"
          type="text"
          autocapitalize="none"
          autocorrect="off"
          spellcheck="false"
          :disabled="disabled"
        />
      </label>
      <div class="agent-field agent-field-policy">
        <label :for="`${id}-policy`" class="form-label">{{ t('app.modals.tunnel.agentPolicy') }}</label>
        <BootstrapSelect v-model="form.policyId" :id="`${id}-policy`" :disabled="disabled || !sqlPolicies.length" :placeholder="t('gateway.selectPolicy')" :options="policyOptions" required />
        <div v-if="!sqlPolicies.length" class="field-note">{{ t('app.modals.tunnel.agentNoPolicies') }}</div>
      </div>
    </div>

    <details ref="advanced" class="agent-access-advanced" @invalid.capture="revealAdvancedSettings">
      <summary>{{ t('app.modals.tunnel.agentAdvanced') }}</summary>
      <div class="agent-fields-grid agent-advanced-body">
        <div class="agent-client-field">
          <label class="form-label" :for="`${id}-cli`">{{ t('app.modals.tunnel.agentCliPath') }}</label>
          <div class="agent-client-controls">
            <input
              :id="`${id}-cli`"
              v-model="form.cliPath"
              class="form-control"
              type="text"
              autocapitalize="none"
              autocorrect="off"
              spellcheck="false"
              :disabled="disabled"
            />
            <button type="button" class="btn btn-sm btn-outline-secondary agent-detect-btn" :aria-label="t('app.modals.tunnel.agentClient')" :disabled="disabled || inlineJumperPending || cliState.status === 'checking'" @click="emit('detect-cli')">
              {{ t('app.modals.tunnel.agentDetect') }}
            </button>
          </div>
          <div v-if="cliText()" class="field-note mt-1" role="status">{{ cliText() }}</div>
        </div>
        <label class="agent-field">
          <span class="form-label">{{ t('app.modals.tunnel.agentTimeout') }}</span>
          <input v-model.number="form.timeoutSeconds" class="form-control" type="number" min="1" max="600" :disabled="disabled" />
        </label>
        <label class="agent-field">
          <span class="form-label">{{ t('app.modals.tunnel.agentMaxRows') }}</span>
          <input v-model.number="form.maxRows" class="form-control" type="number" min="1" max="100000" :disabled="disabled" />
        </label>
        <div class="form-check agent-tls">
          <input :id="`${id}-tls`" v-model="form.tls" class="form-check-input" type="checkbox" :disabled="disabled" />
          <label class="form-check-label" :for="`${id}-tls`">{{ t('app.modals.tunnel.agentTls') }}</label>
        </div>
      </div>
    </details>

    <div v-if="!hideTest || inlineJumperPending || testState?.message" class="d-flex flex-wrap align-items-center gap-2 mt-3">
      <button v-if="!hideTest" type="button" class="btn btn-sm btn-outline-primary" :disabled="testDisabled()" @click="emit('test')">
        {{ testState?.status === 'testing' ? t('app.modals.tunnel.agentTesting') : t('app.modals.tunnel.agentTest') }}
      </button>
      <span v-if="inlineJumperPending" class="field-note">{{ t('app.modals.tunnel.agentDraftTestPending') }}</span>
      <span
        v-if="testState?.message"
        class="test-result"
        :class="{ success: testState.status === 'success', error: testState.status === 'error' }"
        role="status"
        aria-live="polite"
      >{{ testState.message }}</span>
    </div>
  </div>
</template>

<style scoped>
.agent-access-fields { min-width: 0; }
.agent-fields-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px 12px; }
.agent-field { display: grid; grid-template-rows: auto auto; align-content: start; min-width: 0; }
.agent-field-policy { grid-column: span 2; }
.agent-access-advanced { margin-top: 12px; border-top: 1px solid var(--lt-border); }
.agent-access-advanced summary { padding: 8px 0; width: fit-content; color: var(--lt-muted); font-size: 13px; cursor: pointer; }
.agent-advanced-body { padding: 2px 0 4px; }
.agent-client-field { grid-column: 1 / -1; min-width: 0; }
.agent-client-controls { display: flex; align-items: center; gap: 8px; }
.agent-client-controls .form-control { min-width: 0; }
.agent-client-controls .agent-detect-btn {
  flex-shrink: 0;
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
.agent-client-controls .agent-detect-btn:hover:not(:disabled) {
  border-color: var(--lt-border-strong);
  background: var(--lt-surface-soft);
  color: var(--lt-ink);
}
.agent-tls { align-self: end; margin-bottom: 0; padding-bottom: 7px; }
@media (max-width: 620px) {
  .agent-fields-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .agent-field-policy { grid-column: 1 / -1; }
}
@media (max-width: 380px) {
  .agent-fields-grid { grid-template-columns: minmax(0, 1fr); }
}
.agent-password-wrap { position: relative; display: flex; align-items: center; }
.agent-password-wrap .form-control.has-eye { padding-right: 32px; }
.agent-password-eye { position: absolute; right: 4px; top: 50%; transform: translateY(-50%); color: var(--lt-muted); padding: 2px 6px; text-decoration: none; }
.agent-password-eye:hover { color: var(--lt-ink); }
.agent-password-meta { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.agent-password-clear-btn { font-size: 12px; text-decoration: none; white-space: nowrap; }
</style>
