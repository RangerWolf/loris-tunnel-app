import { createApp, h, nextTick } from 'vue'
import 'bootstrap/dist/css/bootstrap.min.css'
import 'bootstrap-icons/font/bootstrap-icons.css'
import '../src/style.css'
import '../src/styles/app-shell.css'
import '../src/styles/ssh-ui-m1.css'
import '../src/styles/providers-page.css'
import '../src/styles/theme-overrides.css'
import '../src/styles/theme.css'
import i18n from '../src/i18n'
import GatewayPage from '../src/components/pages/GatewayPage.vue'
import { useGatewayResources } from '../src/composables/useGatewayResources'

const clone = (value) => structuredClone(value)
const state = {
  toolPermissions: {
    viewTunnels: true,
    runTunnels: false,
    editTunnels: false,
    viewProviders: false,
    manageJumpers: false,
    ssh: true,
    database: true,
  },
  readonlyGroups: [],
  dbReadonlyGroups: [],
  environment: 'dev',
  running: false,
  mcpStarting: false,
  mcpError: '',
  viewTunnelsDefaultPending: false,
  mcp: { enabled: false, port: 23456 },
  jumpers: [],
  tunnels: [],
  policies: [],
  resources: [],
  defaultsInitialized: true,
  defaultsError: '',
}
const calls = { configureMCP: [] }
const app = {
  GetGateway: async () => clone(state),
  GetState: async () => clone({ jumpers: [], tunnels: [], groups: [], activeSlots: 0, backendEnvironment: 'dev' }),
  GetGatewayPolicyDefaults: async (kind) => clone(state.policies.find((policy) => policy.type === kind && policy.mode === 'readonly') || null),
  RetryGatewayPolicyDefaults: async () => clone(state),
  ConfigureGatewayMCP: async (settings) => {
    calls.configureMCP.push({ ...settings })
    state.running = !!settings.enabled
    state.mcp = { enabled: !!settings.enabled, port: Number(settings.port) }
    return clone(state)
  },
  SetGatewayToolPermission: async (key, enabled) => {
    if (!state.toolPermissions || !(key in state.toolPermissions)) {
      throw new Error('UNKNOWN_TOOL_PERMISSION')
    }
    state.toolPermissions = { ...state.toolPermissions, [key]: Boolean(enabled) }
    return clone(state)
  },
  DetectGatewayCLI: async () => ({ status: 'cliFound', version: '8.0' }),
  CheckGatewaySSHKey: async () => ({ source: 'local', stage: 'local', status: 'ok' }),
  TestGatewayConnectionDraft: async () => ({ ok: true, verificationToken: 'token' }),
  SaveGatewayResource: async () => clone(state),
  DeleteGatewayResource: async () => clone(state),
  EnableGatewayResource: async () => clone(state),
  TestGatewayResource: async () => clone(state),
  RebindGatewayResource: async () => clone(state),
  DeleteGatewayPolicy: async () => clone(state),
  SaveGatewayPolicy: async () => clone(state),
  TestGatewayConnection: async () => ({ ok: true }),
  RotateGatewayToken: async () => clone(state),
  GetGatewayMCPJSON: async () => '{}',
  CreateGatewayPolicyCategory: async () => clone(state),
  UpdateGatewayPolicyCategory: async () => clone(state),
  DeleteGatewayPolicyCategory: async () => clone(state),
}
window.go = { main: { App: app } }
window.runtime = { EventsOnMultiple: () => () => {} }
const gateway = useGatewayResources()
window.__gatewayHarness = {
  state,
  calls,
  gateway,
  pushState(patch) {
    Object.assign(state, patch)
    return gateway.applyState(clone(state))
  },
}
i18n.global.locale.value = 'zh-CN'
document.documentElement.lang = 'zh-CN'
createApp({ render: () => h(GatewayPage, { jumperOpen: false }) }).use(i18n).mount('#app')
await nextTick()
