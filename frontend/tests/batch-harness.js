import { createApp, nextTick } from 'vue'
import 'bootstrap/dist/css/bootstrap.min.css'
import 'bootstrap/dist/js/bootstrap.bundle.min.js'
import 'bootstrap-icons/font/bootstrap-icons.css'
import '../src/style.css'
import '../src/styles/app-shell.css'
import '../src/styles/ssh-ui-m1.css'
import '../src/styles/providers-page.css'
import '../src/styles/theme-overrides.css'
import '../src/styles/theme.css'
import i18n from '../src/i18n'
import Harness from './BatchChainHarness.vue'

const clone = (value) => structuredClone(value)
const readonlyGroups = [
  { id: 'system', commands: 'hostname, whoami, date' },
  { id: 'process', commands: 'ps, top' },
]
const dbReadonlyGroups = [
  { id: 'sql_query', commands: 'SELECT, WITH, UNION' },
  { id: 'sql_meta', commands: 'SHOW, DESCRIBE, EXPLAIN' },
]
const jumpers = [
  { id: 1, name: 'jumper-a', host: '10.0.0.1', port: 22, user: 'ops', authType: 'ssh_key', keyPath: '~/.ssh/id_rsa', syncId: 'sync-a' },
]
const policies = [
  { id: 'ssh-ro', name: 'SSH Read-Only', type: 'ssh', mode: 'readonly', preset: true, rules: [], enabledGroups: ['system', 'process'], customCommands: {}, customCategories: [], allowPipeline: false, allowGlob: false, allowStderrMerge: false },
  { id: 'sql-ro', name: 'SQL Read-Only', type: 'sql', mode: 'readonly', preset: true, rules: ['SELECT', 'SHOW', 'DESCRIBE', 'EXPLAIN'], enabledGroups: ['sql_query', 'sql_meta'], customCommands: {}, customCategories: [] },
]
const state = {
  readonlyGroups,
  dbReadonlyGroups,
  environment: 'dev',
  running: false,
  mcp: { enabled: false, port: 18765 },
  jumpers,
  tunnels: [],
  policies,
  resources: [],
  defaultsInitialized: true,
  defaultsError: '',
}
let nextTunnelId = 201
let nextResourceId = 1
let failOnceFor = 'batch-pg'
let failNextSave = false
const calls = { saveResource: [] }

const app = {
  GetGateway: () => clone(state),
  GetState: () => clone({ jumpers, tunnels: state.tunnels, groups: [], activeSlots: 0, backendEnvironment: 'dev' }),
  GetGatewayPolicyDefaults: (kind) => clone(policies.find((policy) => policy.type === kind && policy.mode === 'readonly')),
  RetryGatewayPolicyDefaults: () => clone(state),
  DetectGatewayCLI: () => ({ status: 'cliFound', version: '8.0' }),
  CheckGatewaySSHKey: () => ({ source: 'local', stage: 'local', status: 'ok' }),
  TestTunnelConnection: async () => ({ ok: true }),
  TestGatewayConnectionDraft: async (input) => ({ ok: true, verificationToken: 'token-' + input.name }),
  CreateTunnel: async (payload) => {
    const tunnel = {
      id: nextTunnelId++,
      name: payload.name,
      provider: payload.provider || 'ssh',
      groupId: 0,
      mode: payload.mode || 'local',
      jumperIds: [...(payload.jumperIds || [])],
      localHost: payload.localHost,
      localPort: payload.localPort,
      remoteHost: payload.remoteHost,
      remotePort: payload.remotePort,
      autoStart: false,
      status: 'stopped',
      description: payload.description || '',
      devTunnel: null,
      cloudflare: null,
      frp: null,
    }
    state.tunnels.push(tunnel)
    return clone(tunnel)
  },
  UpdateTunnel: async (id, payload) => {
    const tunnel = state.tunnels.find((item) => item.id === Number(id))
    if (!tunnel) throw new Error('tunnel not found')
    Object.assign(tunnel, payload, { id: tunnel.id })
    return clone(tunnel)
  },
  SaveGatewayResource: async (input) => {
    calls.saveResource.push(clone(input))
    if (failNextSave) {
      failNextSave = false
      throw new Error('CONNECTION_FAILED')
    }
    if (input.name === failOnceFor) {
      failOnceFor = ''
      throw new Error('CONNECTION_FAILED')
    }
    const tunnelId = Number(input.tunnelId) || 0
    const tunnel = state.tunnels.find((item) => item.id === tunnelId)
    const resolvedJumperIds = Array.isArray(input.jumperIds) && input.jumperIds.length
      ? input.jumperIds
      : (tunnel?.jumperIds?.length ? tunnel.jumperIds : [1])
    const resource = {
      id: 'res-' + nextResourceId++,
      name: input.name,
      type: input.type || (input.targetMode === 'direct' ? 'ssh' : 'mysql'),
      targetMode: input.targetMode || '',
      tunnelId,
      tunnelName: tunnel?.name || '',
      policyId: input.policyId,
      username: input.username,
      authType: input.authType || 'ssh_key',
      keyPath: input.keyPath || '',
      keySource: input.keySource || 'local',
      database: input.database || '',
      tls: !!input.tls,
      cliPath: input.cliPath || '',
      timeoutSeconds: input.timeoutSeconds || 30,
      maxRows: input.maxRows || 1000,
      jumperIds: [...resolvedJumperIds],
      jumperNames: ['jumper-a'],
      address: input.targetMode === 'direct' ? `${input.targetHost}:${input.targetPort}` : '',
      targetHost: input.targetHost || '',
      targetPort: input.targetPort || 0,
      verified: !!input.verificationToken,
      enabled: false,
      problem: input.verificationToken ? '' : 'connection verification required',
      sshTargetMode: input.sshTargetMode || 'fixed',
      sshTargetScope: input.sshTargetScope || 'whitelist',
      sshTargetCidrs: input.sshTargetCidrs || [],
    }
    const index = state.resources.findIndex((item) => input.id && item.id === input.id)
    if (index >= 0) state.resources.splice(index, 1, { ...state.resources[index], ...resource, id: input.id })
    else state.resources.push(resource)
    return clone(state)
  },
  TestGatewayResource: async (id) => {
    const resource = state.resources.find((item) => item.id === id)
    if (!resource) throw new Error('resource not found')
    resource.verified = true
    resource.problem = ''
    return clone(state)
  },
  EnableGatewayResource: async (id, enabled) => {
    const resource = state.resources.find((item) => item.id === id)
    if (!resource) throw new Error('resource not found')
    resource.enabled = Boolean(enabled)
    return clone(state)
  },
  DeleteGatewayResource: async (id) => {
    state.resources = state.resources.filter((item) => item.id !== id)
    return clone(state)
  },
  DeleteTunnel: async (id) => {
    if (state.resources.some((item) => Number(item.tunnelId) === Number(id))) {
      throw new Error('tunnel is referenced by a gateway resource')
    }
    state.tunnels = state.tunnels.filter((item) => item.id !== Number(id))
  },
  ConfigureGatewayMCP: async (settings) => {
    state.running = !!settings.enabled
    state.mcp = { enabled: !!settings.enabled, port: settings.port }
    return clone(state)
  },
}

window.go = { main: { App: app } }
window.runtime = { EventsOnMultiple: () => () => {} }
window.__batchHarness = {
  state,
  calls,
  setFailNextSave(value) { failNextSave = !!value },
}
i18n.global.locale.value = 'zh-CN'
document.documentElement.lang = 'zh-CN'
createApp(Harness).use(i18n).mount('#app')
await nextTick()
