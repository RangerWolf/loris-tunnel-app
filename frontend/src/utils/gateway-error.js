const gatewayPattern = /GW:(hop_\d+|target|key):([A-Z][A-Z0-9_]*)/

const messages = {
  KEY_EMPTY: 'errKeyEmpty',
  KEY_NOT_FOUND: 'errKeyNotFound',
  KEY_DIRECTORY: 'errKeyDirectory',
  KEY_PERMISSION: 'errKeyPermission',
  KEY_PASSPHRASE_REQUIRED: 'errKeyPassphraseRequired',
  KEY_PASSPHRASE_WRONG: 'errKeyPassphraseWrong',
  KEY_PARSE: 'errKeyParse',
  REMOTE_NOT_FOUND: 'errRemoteNotFound',
  REMOTE_DIRECTORY: 'errRemoteDirectory',
  REMOTE_PERMISSION: 'errRemotePermission',
  REMOTE_ENCRYPTED: 'errRemoteEncrypted',
  REMOTE_CLIENT_MISSING: 'errRemoteClientMissing',
  KEY_MISMATCH: 'errKeyMismatch',
  HOST_KEY_UNKNOWN: 'errHostKeyUnknown',
  HOST_KEY_CHANGED: 'errHostKeyChanged',
  AUTH_FAILED: 'errAuthFailed',
  CONNECTION_REFUSED: 'errConnectionRefused',
  TIMEOUT: 'errTimeout',
  CANCELED: 'errCanceled',
  CONNECTION_FAILED: 'errConnectionFailed',
  DIAL_FAILED: 'errDialFailed',
  TARGET_HOST_REQUIRED: 'errTargetHostRequired',
  TARGET_HOST_NOT_ALLOWED: 'errTargetHostNotAllowed',
  INVALID_TARGET_HOST: 'errInvalidTargetHost',
  TARGET_NOT_ALLOWED: 'errTargetNotAllowed',
  ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation',
  DYNAMIC_PASSWORD_UNSUPPORTED: 'errDynamicPasswordUnsupported',
  INVALID_TARGET_SCOPE: 'errInvalidTargetScope',
  INVALID_TARGET_MODE: 'errInvalidTargetMode',
}

const localHintCodes = new Set([
  'KEY_DIRECTORY',
  'KEY_PERMISSION',
  'KEY_PASSPHRASE_REQUIRED',
  'KEY_PASSPHRASE_WRONG',
  'KEY_PARSE',
])

export function parseGatewayError(message) {
  const match = gatewayPattern.exec(String(message ?? ''))
  if (!match) return null
  return { place: match[1], code: match[2] }
}

export function initialKeySource(row) {
  if (!row || row.authType !== 'ssh_key') return 'local'
  if (row.keySource === 'auto' || row.keySource === 'jumper' || row.keySource === 'local') return row.keySource
  return 'local'
}

export function payloadKeySource(isDatabase, authType, keySource) {
  if (isDatabase || authType !== 'ssh_key') return ''
  if (keySource === 'auto' || keySource === 'jumper') return keySource
  return 'local'
}

const keyMessages = {
  KEY_EMPTY: 'errKeyEmpty',
  KEY_NOT_FOUND: 'errKeyNotFound',
  KEY_DIRECTORY: 'errKeyDirectory',
  KEY_PERMISSION: 'errKeyPermission',
  KEY_PASSPHRASE_REQUIRED: 'errKeyPassphraseRequired',
  KEY_PASSPHRASE_WRONG: 'errKeyPassphraseWrong',
  KEY_PARSE: 'errKeyParse',
  REMOTE_NOT_FOUND: 'errRemoteNotFound',
  REMOTE_DIRECTORY: 'errRemoteDirectory',
  REMOTE_PERMISSION: 'errRemotePermission',
  REMOTE_ENCRYPTED: 'errRemoteEncrypted',
  REMOTE_CLIENT_MISSING: 'errRemoteClientMissing',
  KEY_MISMATCH: 'errKeyMismatch',
  HOST_KEY_UNKNOWN: 'errHostKeyUnknown',
  HOST_KEY_CHANGED: 'errHostKeyChanged',
  AUTH_FAILED: 'errAuthFailed',
  CONNECTION_REFUSED: 'errConnectionRefused',
  TIMEOUT: 'errTimeout',
  CANCELED: 'errCanceled',
  CONNECTION_FAILED: 'errConnectionFailed',
  DIAL_FAILED: 'errDialFailed',
  TARGET_HOST_REQUIRED: 'errTargetHostRequired',
  TARGET_HOST_NOT_ALLOWED: 'errTargetHostNotAllowed',
  INVALID_TARGET_HOST: 'errInvalidTargetHost',
  TARGET_NOT_ALLOWED: 'errTargetNotAllowed',
  ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation',
  DYNAMIC_PASSWORD_UNSUPPORTED: 'errDynamicPasswordUnsupported',
  INVALID_TARGET_SCOPE: 'errInvalidTargetScope',
  INVALID_TARGET_MODE: 'errInvalidTargetMode',
}

// Formats a CheckGatewaySSHKey result for the line under the key input.
// A wide-permission warning still means the key parsed successfully.
export function formatKeyCheck(result, t) {
  if (!result) return null
  if (result.pending) return { tone: 'pending', text: t('gateway.checking') }
  if (result.status === 'ok' || result.status === 'warning') {
    if (result.warning === 'KEY_PERMISSION_WIDE') {
      return { tone: 'warning', text: t('gateway.keyPermissionWide', { mode: result.mode || '0644' }) }
    }
    return { tone: 'ok', text: t('gateway.keyVerifyOk') }
  }
  const key = keyMessages[result.status]
  return { tone: 'error', text: key ? t('gateway.' + key) : (result.status || t('gateway.errConnectionFailed')) }
}

function placeLabel(place, t) {
  const hop = /^hop_(\d+)$/.exec(place)
  if (hop) return t('gateway.placeHop', { n: hop[1] })
  return t('gateway.placeTarget')
}

export function formatGatewayDiagnostic(message, t) {
  const parsed = parseGatewayError(message)
  if (!parsed) return null
  if (parsed.code === 'KEY_NOT_FOUND_BOTH') {
    const text = t('gateway.keyNotFoundBoth')
    return { ...parsed, field: text, summary: text }
  }
  const key = messages[parsed.code] || 'errConnectionFailed'
  const detail = t('gateway.' + key)
  const field = `${placeLabel(parsed.place, t)} · ${detail}`
  const hint = parsed.place === 'target' && localHintCodes.has(parsed.code) ? t('gateway.keyLocalHint') : ''
  return { ...parsed, field, summary: hint ? `${field} ${hint}` : field }
}
