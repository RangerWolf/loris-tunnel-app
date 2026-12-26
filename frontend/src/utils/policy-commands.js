// Shared parsing and risk helpers for the SSH policy editor.
export const COMMAND_NAME_PATTERN = /^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,127}$/
export const MAX_CATEGORY_COMMANDS = 200
export const MAX_CATEGORY_NAME_LENGTH = 50

const HIGH_RISK_COMMANDS = new Set([
  'sh', 'bash', 'dash', 'zsh', 'ksh', 'fish', 'csh', 'tcsh', 'ash', 'busybox', 'python', 'python2',
  'python3', 'pypy', 'perl', 'ruby', 'node', 'nodejs', 'deno', 'bun', 'php', 'lua', 'luajit', 'tclsh',
  'wish', 'awk', 'gawk', 'mawk', 'nawk', 'sed', 'find', 'xargs', 'env', 'exec', 'eval', 'command',
  'source', 'sudo', 'su', 'doas', 'pkexec', 'curl', 'wget', 'nc', 'ncat', 'netcat', 'socat', 'telnet',
  'ssh', 'scp', 'sftp', 'rsync', 'ftp', 'tftp', 'dd', 'rm', 'rmdir', 'mv', 'cp', 'install',
  'chmod', 'chown', 'chgrp', 'chattr', 'truncate', 'shred', 'tee', 'tar', 'zip', 'unzip', 'gzip', 'gunzip',
  'bzip2', 'xz', 'git', 'openssl', 'gpg', 'crontab', 'at', 'batch', 'systemctl', 'service', 'supervisorctl', 'docker',
  'podman', 'kubectl', 'helm', 'vi', 'vim', 'nano', 'emacs', 'ed', 'less', 'more', 'man', 'make',
  'cmake', 'kill', 'pkill', 'killall', 'reboot', 'shutdown', 'halt', 'poweroff', 'init', 'passwd', 'usermod', 'useradd',
  'userdel', 'groupadd', 'visudo', 'mount', 'umount', 'fdisk', 'parted', 'mkfs', 'iptables', 'nft', 'firewall-cmd', 'sysctl',
  'modprobe', 'insmod', 'rmmod', 'setfacl', 'chroot', 'nsenter', 'unshare', 'script', 'screen', 'tmux', 'nohup', 'timeout',
  'watch', 'parallel', 'java', 'gcc', 'g++', 'cc', 'clang', 'go', 'cargo', 'rustc',
])

const HIGH_RISK_PREFIXES = ['python', 'perl', 'ruby', 'php', 'lua']

export function isHighRiskCommand(name) {
  const base = String(name ?? '').trim().toLowerCase()
  if (!base) return false
  if (HIGH_RISK_COMMANDS.has(base)) return true
  return HIGH_RISK_PREFIXES.some(prefix => base.startsWith(prefix))
}

export function highRiskCommandsIn(commands = []) {
  const out = []
  for (const raw of commands) {
    const name = String(raw ?? '').trim()
    if (name && isHighRiskCommand(name) && !out.includes(name)) out.push(name)
  }
  return out
}

export function parseCommandLines(text) {
  const lines = String(text ?? '').split(/\r?\n/)
  const commands = []
  const errors = []
  const seen = new Set()
  lines.forEach((raw, index) => {
    const value = raw.trim()
    if (!value) return
    if (!COMMAND_NAME_PATTERN.test(value)) {
      errors.push({ line: index + 1, value })
      return
    }
    if (seen.has(value)) return
    seen.add(value)
    commands.push(value)
  })
  return { commands, errors }
}

export function validateCategoryInput({ name, text, categories = [], editingKey = '' } = {}) {
  const trimmed = String(name ?? '').trim()
  const errors = []
  if (!trimmed) errors.push({ type: 'nameRequired' })
  else if ([...trimmed].length > MAX_CATEGORY_NAME_LENGTH || trimmed.length > 100) errors.push({ type: 'nameTooLong' })
  else if (categories.some(category => category.key !== editingKey &&
    String(category.name ?? '').trim().toLowerCase() === trimmed.toLowerCase())) errors.push({ type: 'duplicateName' })
  const parsed = parseCommandLines(text)
  for (const item of parsed.errors) errors.push({ type: 'invalidLine', line: item.line, value: item.value })
  if (!parsed.commands.length) errors.push({ type: 'empty' })
  else if (parsed.commands.length > MAX_CATEGORY_COMMANDS) errors.push({ type: 'tooMany' })
  return { name: trimmed, commands: parsed.commands, errors, highRisk: highRiskCommandsIn(parsed.commands) }
}
