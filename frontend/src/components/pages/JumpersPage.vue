<script setup>
import { useI18n } from 'vue-i18n'
import TooltipText from '../common/TooltipText.vue'
import ProviderResourceToolbar from '../common/ProviderResourceToolbar.vue'
import ProviderRowActions from '../common/ProviderRowActions.vue'
import { agentStatsForJumper } from '../../utils/gateway-resources'

const props = defineProps({
  jumpers: { type: Array, required: true },
  totalCount: { default: null },
  tunnels: { type: Array, default: () => [] },
  searchQuery: { type: String, default: '' },
  gatewayLoadState: { type: String, default: 'loading' },
  agentStatsByJumperId: { type: Object, default: () => new Map() },
  agentCandidateCounts: { type: Object, default: () => new Map() },
})

const emit = defineEmits([
  'copy-jumper',
  'edit-jumper',
  'delete-jumper',
  'update-search-query',
  'import-jumper',
  'new-jumper',
  'view-jumper-tunnels',
  'view-allowed-resources',
  'new-tunnel-for-jumper',
  'batch-add-for-jumper',
  'batch-agent-for-jumper',
  'retry-gateway',
])

const { t } = useI18n()

function endpoint(jumper) {
  const host = String(jumper?.host || '')
  const port = String(jumper?.port ?? '')
  if (host.includes(':') && !host.startsWith('[')) return `[${host}]:${port}`
  return `${host}:${port}`
}

function keyFileName(path) {
  const value = String(path || '').trim()
  if (!value) return ''
  const parts = value.split(/[/\\]/)
  return parts[parts.length - 1] || value
}

function shortAuth(type) {
  if (type === 'ssh_key') return t('app.providers.resources.auth.sshKey')
  if (type === 'password') return t('app.providers.resources.auth.password')
  if (type === 'ssh_agent') return t('app.providers.resources.auth.sshAgent')
  return t('app.providers.resources.auth.unknown')
}

function authFile(jumper) {
  if (jumper?.authType !== 'ssh_key') return ''
  return keyFileName(jumper.keyPath)
}

function nameTitle(jumper) {
  const name = String(jumper?.name || '')
  const notes = String(jumper?.notes || '').trim()
  return notes ? `${name}\n${notes}` : name
}

function linkedNames(jumper) {
  const id = String(jumper?.id)
  const names = []
  const seen = new Set()
  for (const tunnel of props.tunnels || []) {
    if ((tunnel?.provider || 'ssh') !== 'ssh') continue
    const ids = Array.isArray(tunnel.jumperIds) ? tunnel.jumperIds : []
    if (!ids.some((item) => String(item) === id)) continue
    const key = tunnel.id ?? `${names.length}`
    if (seen.has(key)) continue
    seen.add(key)
    names.push(String(tunnel.name || ''))
  }
  return names
}

function linkText(count) {
  return count ? t('app.providers.resources.linkedCount', { count }) : t('app.providers.resources.unlinked')
}

function agentStat(jumper) {
  return agentStatsForJumper(props.agentStatsByJumperId, jumper?.id)
}

function agentAllowedCount(jumper) {
  return Number(agentStat(jumper)?.total) || 0
}

function agentAllowedTitle(jumper) {
  const stat = agentStat(jumper)
  return t('app.providers.resources.agentAllowedTitle', {
    total: Number(stat?.total) || 0,
    ssh: Number(stat?.ssh) || 0,
    database: Number(stat?.database) || 0,
  })
}

function agentCandidateCount(jumper) {
  const id = Number(jumper?.id)
  if (!Number.isSafeInteger(id) || id <= 0) return 0
  if (props.agentCandidateCounts instanceof Map) return Number(props.agentCandidateCounts.get(id)) || 0
  return Number(props.agentCandidateCounts?.[String(id)]) || 0
}

function menuItems(jumper) {
  const candidates = agentCandidateCount(jumper)
  return [
    { key: 'new-tunnel', label: t('app.jumpers.actions.newTunnel'), icon: 'bi-plus-lg' },
    { key: 'batch-add', label: t('app.jumpers.actions.batchAdd'), icon: 'bi-plus-square' },
    {
      key: 'batch-agent',
      label: t('app.jumpers.actions.batchAgent'),
      icon: 'bi-database-add',
      disabled: candidates === 0,
      title: candidates === 0 ? t('app.jumpers.actions.batchAgentEmpty') : '',
    },
    { key: 'clone', label: t('app.providers.resourceActions.clone'), icon: 'bi-copy', separatorBefore: true },
    { key: 'delete', label: t('app.jumpers.actions.delete'), icon: 'bi-trash3', danger: true, separatorBefore: true },
  ]
}

function onAction(key, jumper) {
  if (key === 'new-tunnel') emit('new-tunnel-for-jumper', jumper.id)
  else if (key === 'batch-add') emit('batch-add-for-jumper', jumper.id)
  else if (key === 'batch-agent') emit('batch-agent-for-jumper', jumper.id)
  else if (key === 'clone') emit('copy-jumper', jumper)
  else if (key === 'delete') emit('delete-jumper', jumper)
}

const searching = () => String(props.searchQuery || '').trim() !== ''
</script>

<template>
  <section class="provider-card">
    <ProviderResourceToolbar
      :title="t('app.providers.resources.jumpers')"
      :total-count="totalCount"
      :visible-count="jumpers.length"
      :search-query="searchQuery"
      :search-placeholder="t('app.providers.resources.searchJumpers')"
      @update-search-query="emit('update-search-query', $event)"
    >
      <template #actions>
        <button type="button" class="btn btn-sm btn-outline-secondary provider-tool-btn" @click="emit('import-jumper')">
          {{ t('app.header.importTunnel') }}
        </button>
        <button type="button" class="btn btn-sm btn-primary provider-tool-btn" @click="emit('new-jumper')">
          {{ t('app.header.newJumper') }}
        </button>
      </template>
    </ProviderResourceToolbar>
    <div class="provider-table-wrap">
      <table class="table align-middle mb-0 provider-table provider-ssh-table">
        <colgroup>
          <col class="provider-col-name" />
          <col class="provider-col-address" />
          <col class="provider-col-auth" />
          <col class="provider-col-links" />
          <col class="provider-col-actions" />
        </colgroup>
        <thead>
          <tr>
            <th>{{ t('app.jumpers.table.name') }}</th>
            <th>{{ t('app.providers.resources.connection') }}</th>
            <th>{{ t('app.jumpers.table.auth') }}</th>
            <th>{{ t('app.providers.resources.linkedColumn') }}</th>
            <th class="text-end">{{ t('app.jumpers.table.action') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!jumpers.length">
            <td colspan="5" class="provider-state-cell">
              <template v-if="totalCount === 0">{{ t('app.providers.resources.emptyJumpers') }}</template>
              <template v-else-if="searching()">
                {{ t('app.providers.resources.noMatch') }}
                <button type="button" class="btn btn-link btn-sm provider-clear-search" @click="emit('update-search-query', '')">
                  {{ t('app.providers.resources.clearSearch') }}
                </button>
              </template>
              <template v-else>—</template>
            </td>
          </tr>
          <tr v-for="jumper in jumpers" :key="jumper.id">
            <td>
              <TooltipText :text="jumper.name" :title="nameTitle(jumper)" class-name="cell-ellipsis provider-name" />
            </td>
            <td>
              <TooltipText :text="endpoint(jumper)" class-name="cell-ellipsis provider-main" />
              <TooltipText :text="t('app.providers.resources.user', { user: jumper.user })" class-name="cell-ellipsis provider-sub" />
            </td>
            <td>
              <TooltipText :text="shortAuth(jumper.authType)" class-name="cell-ellipsis provider-main" />
              <TooltipText
                v-if="authFile(jumper)"
                :text="authFile(jumper)"
                :title="jumper.keyPath"
                class-name="cell-ellipsis provider-sub"
              />
            </td>
            <td>
              <button
                v-if="linkedNames(jumper).length"
                type="button"
                class="provider-link-btn cell-ellipsis provider-main"
                :title="linkedNames(jumper).join(', ')"
                @click="emit('view-jumper-tunnels', jumper.id)"
              >
                {{ linkText(linkedNames(jumper).length) }}
              </button>
              <TooltipText
                v-else
                :text="linkText(0)"
                :title="linkText(0)"
                class-name="cell-ellipsis provider-muted"
              />
              <button
                v-if="gatewayLoadState === 'error'"
                type="button"
                class="provider-link-btn cell-ellipsis provider-sub provider-agent-stat"
                :title="t('app.providers.resources.agentLoadFailed')"
                :aria-label="t('app.providers.resources.agentLoadFailed')"
                @click="emit('retry-gateway')"
              >
                {{ t('app.providers.resources.agentUnknown') }}
              </button>
              <span
                v-else-if="gatewayLoadState !== 'ready'"
                class="cell-ellipsis provider-sub provider-agent-stat provider-muted"
              >
                {{ t('app.providers.resources.agentLoading') }}
              </span>
              <button
                v-else-if="agentAllowedCount(jumper) > 0"
                type="button"
                class="provider-link-btn cell-ellipsis provider-sub provider-agent-stat is-active"
                :title="agentAllowedTitle(jumper)"
                :aria-label="agentAllowedTitle(jumper)"
                @click="emit('view-allowed-resources', jumper.id)"
              >
                {{ t('app.providers.resources.agentAllowed', { count: agentAllowedCount(jumper) }) }}
              </button>
              <span
                v-else
                class="cell-ellipsis provider-sub provider-agent-stat provider-muted"
                :title="agentAllowedTitle(jumper)"
              >
                {{ t('app.providers.resources.agentAllowed', { count: 0 }) }}
              </span>
            </td>
            <td class="text-end provider-actions-cell">
              <ProviderRowActions
                :primary="{ label: t('app.jumpers.actions.edit'), icon: 'bi-pencil', disabled: false }"
                :items="menuItems(jumper)"
                :menu-label="t('app.providers.resourceActions.more')"
                @primary="emit('edit-jumper', jumper)"
                @select="onAction($event, jumper)"
              />
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
