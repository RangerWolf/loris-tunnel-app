import toolReference from './mcp-tool-reference.json'

export const MCP_TOOL_REFERENCE = toolReference

export const DEFAULT_GUIDE_TASK_ID = 'view_tunnels'

export const MCP_GUIDE_GROUPS = [
  {
    id: 'tunnels',
    tasks: ['view_tunnels', 'toggle_tunnel', 'save_tunnel', 'view_providers', 'save_jumper'],
  },
  {
    id: 'remote',
    tasks: ['view_resources', 'ssh_exec', 'create_ssh', 'db_schema', 'db_query'],
  },
  {
    id: 'policies',
    tasks: ['view_policies', 'propose_policy'],
  },
]

export const MCP_GUIDE_TASKS = {
  view_tunnels: {
    id: 'view_tunnels',
    group: 'tunnels',
    write: false,
    steps: [
      { tool: 'list_tunnels', optional: false },
    ],
  },
  toggle_tunnel: {
    id: 'toggle_tunnel',
    group: 'tunnels',
    write: true,
    steps: [
      { tool: 'list_tunnels', optional: true },
      { tool: 'set_tunnel_running', optional: false, confirmBefore: true },
    ],
  },
  save_tunnel: {
    id: 'save_tunnel',
    group: 'tunnels',
    write: true,
    steps: [
      { tool: 'list_providers', optional: true },
      { tool: 'list_tunnels', optional: true },
      { tool: 'save_tunnel', optional: false, confirmBefore: true },
    ],
  },
  view_providers: {
    id: 'view_providers',
    group: 'tunnels',
    write: false,
    steps: [
      { tool: 'list_providers', optional: false },
    ],
  },
  save_jumper: {
    id: 'save_jumper',
    group: 'tunnels',
    write: true,
    steps: [
      { tool: 'list_providers', optional: true },
      { tool: 'save_jumper', optional: false, confirmBefore: true },
    ],
  },
  view_resources: {
    id: 'view_resources',
    group: 'remote',
    write: false,
    steps: [
      { tool: 'list_resources', optional: false },
      { tool: 'get_resource', optional: true },
    ],
  },
  ssh_exec: {
    id: 'ssh_exec',
    group: 'remote',
    write: false,
    steps: [
      { tool: 'list_resources', optional: false },
      { tool: 'get_resource', optional: false },
      { tool: 'preflight_ssh', optional: false },
      { tool: 'execute_ssh', optional: true },
    ],
  },
  create_ssh: {
    id: 'create_ssh',
    group: 'remote',
    write: true,
    steps: [
      { tool: 'list_resources', optional: true },
      { tool: 'list_providers', optional: true },
      { tool: 'create_ssh_connection', optional: false, confirmBefore: true },
    ],
  },
  db_schema: {
    id: 'db_schema',
    group: 'remote',
    write: false,
    steps: [
      { tool: 'list_resources', optional: false },
      { tool: 'list_databases', optional: true },
      { tool: 'list_tables', optional: true },
      { tool: 'describe_table', optional: false },
    ],
  },
  db_query: {
    id: 'db_query',
    group: 'remote',
    write: false,
    steps: [
      { tool: 'list_resources', optional: false },
      { tool: 'list_databases', optional: true },
      { tool: 'list_tables', optional: true },
      { tool: 'describe_table', optional: true },
      { tool: 'execute_query', optional: false },
    ],
  },
  view_policies: {
    id: 'view_policies',
    group: 'policies',
    write: false,
    steps: [
      { tool: 'list_policies', optional: false },
      { tool: 'get_policy', optional: false },
    ],
  },
  propose_policy: {
    id: 'propose_policy',
    group: 'policies',
    write: true,
    steps: [
      { tool: 'list_policies', optional: true },
      { tool: 'get_policy', optional: true },
      { tool: 'draft_policy_change', optional: false },
      { tool: 'submit_policy_change', optional: false, confirmBefore: true },
      { tool: 'discard_policy_change', optional: true },
    ],
  },
}

export function getGuideTask(taskId) {
  return MCP_GUIDE_TASKS[taskId] || null
}

export function getTaskTools(taskId) {
  const task = getGuideTask(taskId)
  if (!task) return []
  const seen = new Set()
  const list = []
  for (const step of task.steps) {
    if (seen.has(step.tool)) continue
    seen.add(step.tool)
    const ref = MCP_TOOL_REFERENCE[step.tool]
    if (ref) list.push({ name: step.tool, ...ref })
  }
  return list
}

// Pure Markdown generator for "Copy Skill Reference". Never accepts runtime
// state, tokens, URLs, or local resource IDs.
export function buildSkillReference(taskId, t) {
  const task = getGuideTask(taskId)
  if (!task || !Array.isArray(task.steps) || !task.steps.length) {
    return { ok: false, markdown: '', error: 'UNKNOWN_TASK' }
  }
  for (const step of task.steps) {
    if (!MCP_TOOL_REFERENCE[step.tool]) {
      return { ok: false, markdown: '', error: 'MISSING_TOOL:' + step.tool }
    }
  }
  const base = `gateway.guide.tasks.${task.id}`
  const title = t(`${base}.skillTitle`)
  const summary = t(`${base}.summary`)
  const prereq = t(`${base}.prereq`)
  const outcome = t(`${base}.outcome`)

  const lines = [
    `## ${title}`,
    '',
    summary,
    '',
    `### ${t('gateway.guide.sections.prereq')}`,
    t('gateway.guide.commonPrereq'),
    prereq,
    t('gateway.guide.toolNameNote'),
    '',
    `### ${t('gateway.guide.sections.steps')}`,
  ]

  task.steps.forEach((step, idx) => {
    const ref = MCP_TOOL_REFERENCE[step.tool]
    const stepText = t(`${base}.steps.${step.tool}`)
    const optionalTag = step.optional ? ` (${t('gateway.guide.optional')})` : ''
    lines.push(`${idx + 1}. \`${step.tool}\`${optionalTag}: ${stepText}`)
    if (step.confirmBefore) {
      lines.push(`   ${t('gateway.guide.confirmStepNote')}`)
    }
    if (ref.example && Object.keys(ref.example).length > 0) {
      lines.push('')
      lines.push(`   ${JSON.stringify(ref.example)}`)
      lines.push('')
    }
  })

  lines.push(`### ${t('gateway.guide.sections.outcome')}`)
  lines.push(outcome)
  lines.push(t('gateway.guide.commonErrors'))
  if (task.write) {
    lines.push(t('gateway.guide.writeStopRule'))
  }

  return {
    ok: true,
    markdown: lines.join('\n').replace(/\n{3,}/g, '\n\n').trim() + '\n',
    error: '',
  }
}
