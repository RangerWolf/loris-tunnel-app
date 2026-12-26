<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import * as backend from '../wailsjs/go/main/App'
import { useGatewayResources } from '../src/composables/useGatewayResources'
import JumpersPage from '../src/components/pages/JumpersPage.vue'
import TunnelsPage from '../src/components/pages/TunnelsPage.vue'
import SSHBatchModal from '../src/components/modals/SSHBatchModal.vue'
import RebindResourceModal from '../src/components/modals/RebindResourceModal.vue'
import { batchAgentCandidates } from '../src/utils/gateway-batch'
import { buildResourcesByTunnelId, splitGatewayResources } from '../src/utils/gateway-resources'
import { formatGatewayDiagnostic } from '../src/utils/gateway-error'

const { t } = useI18n()
const gateway = useGatewayResources()
const {
  state,
  gatewayLoadState,
  agentStatsByJumperId,
  rowBusyIds,
  rowErrors,
} = gateway
const jumpers = ref([])
const tunnels = ref([])
const resourceSplit = computed(() => splitGatewayResources(state.value?.resources ?? [], {
  tunnels: tunnels.value,
  jumpers: jumpers.value,
}))
const resourcesByTunnelId = computed(() => buildResourcesByTunnelId(state.value?.resources ?? [], {
  tunnels: tunnels.value,
  jumpers: jumpers.value,
}))
const sshResources = computed(() => resourceSplit.value.servers)
const legacyResources = computed(() => resourceSplit.value.legacy)
const pendingTunnelActions = new Map()
const modal = ref({ show: false, mode: 'add', jumperId: 0 })
const showRebind = ref(false)
const legacyDatabase = {
  id: 'legacy-test', name: 'legacy-test', type: 'mysql', targetMode: 'direct',
  targetHost: '10.0.0.11', targetPort: 3306, username: 'reader', policyId: 'sql-ro',
}
const agentCandidateCounts = computed(() => {
  const counts = new Map()
  for (const jumper of jumpers.value) {
    counts.set(jumper.id, batchAgentCandidates(tunnels.value, state.value?.resources ?? [], jumper.id).length)
  }
  return counts
})
async function refresh() {
  const appState = await backend.GetState()
  jumpers.value = Array.isArray(appState?.jumpers) ? appState.jumpers : []
  tunnels.value = Array.isArray(appState?.tunnels) ? appState.tunnels : []
  await gateway.refresh()
}
function openBatchAdd(jumperId) {
  modal.value = { show: true, mode: 'add', jumperId }
}
function openAgentConfig(jumperId) {
  modal.value = { show: true, mode: 'agent', jumperId }
}
async function onChanged() {
  await refresh()
}
function formatError(message) {
  return formatGatewayDiagnostic(message, t)?.summary || message
}
function onSetResourceEnabled(payload) {
  void gateway.setResourceEnabled(payload.id, payload.enabled)
}
function onConfigureAgent(tunnel) {
  const list = resourcesByTunnelId.value.get(Number(tunnel?.id)) || []
  if (list.length === 1) {
    void gateway.setResourceEnabled(list[0].id, !list[0].enabled)
  }
}
function onRemoveResource(resource) {
  void gateway.removeResource(resource.id)
}
onMounted(async () => {
  await refresh()
  document.documentElement.dataset.harnessReady = 'true'
})
</script>

<template>
  <main class="harness-page">
    <section id="jumpers-section">
      <button id="open-agent-config" type="button" class="btn btn-sm btn-outline-primary" @click="openAgentConfig(1)">
        配置已有账号
      </button>
      <button id="open-rebind" type="button" @click="showRebind = true">关联历史连接</button>
      <JumpersPage
        :jumpers="jumpers"
        :tunnels="tunnels"
        :gateway-load-state="gatewayLoadState"
        :agent-stats-by-jumper-id="agentStatsByJumperId"
        :agent-candidate-counts="agentCandidateCounts"
        @batch-add-for-jumper="openBatchAdd"
      />
    </section>
    <section id="tunnels-section">
      <TunnelsPage
        :tunnels="tunnels"
        :pending-tunnel-actions="pendingTunnelActions"
        :mode-options="[]"
        :tunnel-ai-debug-states="{}"
        :get-tunnel-jumper-label="() => 'jumper-a'"
        :resources-by-tunnel-id="resourcesByTunnelId"
        :ssh-resources="sshResources"
        :legacy-resources="legacyResources"
        :row-busy-ids="rowBusyIds"
        :row-errors="rowErrors"
        :jumpers="jumpers"
        :policies="state?.policies || []"
        :format-error="formatError"
        @set-resource-enabled="onSetResourceEnabled"
        @remove-resource="onRemoveResource"
        @configure-agent="onConfigureAgent"
      />
    </section>
    <RebindResourceModal
      :show="showRebind"
      :resource="legacyDatabase"
      :tunnels="tunnels"
      :jumpers="jumpers"
      :policies="state?.policies || []"
      @close="showRebind = false"
    />
    <SSHBatchModal
      :show="modal.show"
      :mode="modal.mode"
      :jumper-id="modal.jumperId"
      :jumpers="jumpers"
      :tunnels="tunnels"
      :gateway-state="state"
      @close="modal.show = false"
      @changed="onChanged"
    />
  </main>
</template>
