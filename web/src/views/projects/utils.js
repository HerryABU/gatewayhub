export const MODE_LABELS = {
  path: '路径式反向代理',
  classic: '经典反向代理'
}

export const STRATEGY_OPTIONS = [
  { value: 'round_robin', label: '轮询（默认）' },
  { value: 'weighted', label: '加权轮询' },
  { value: 'least_conn', label: '最少连接' },
  { value: 'ip_hash', label: 'IP 哈希（会话保持）' }
]

export const MATCH_OPTIONS = [
  { value: 'prefix', label: '路径前缀（prefix）' },
  { value: 'exact', label: '精确匹配（exact）' },
  { value: 'regex', label: '正则匹配（regex）' }
]

export function emptyProject() {
  return {
    name: '',
    mode: 'classic',
    enabled: true,
    description: '',
    prefix: '',
    domains: [],
    listen: '',
    match_type: 'prefix',
    path_pattern: '/',
    backends: [{ url: '', weight: 1, backup: false }],
    strategy: 'round_robin',
    tls: { enabled: false, cert_file: '', key_file: '', auto: false },
    options: {
      timeout: 10,
      tls_skip_verify: false,
      websocket: false,
      gzip: false,
      force_https: false,
      rate_limit: '',
      rate_burst: 5,
      basic_auth_users: '',
      ip_allow: '',
      ip_deny: '',
      request_headers: {},
      response_headers: {},
      strip_prefix: '',
      add_prefix: '',
      backend_path: '',
      health_check_path: '',
      auto_config: true,
      passthrough: false,
      cookie_hat: ''
    }
  }
}

export function entryText(p) {
  if (p.mode === 'path') return '/' + (p.prefix || '转发名') + '/...'
  const host = p.domains && p.domains.length ? p.domains.join(', ') : '任意域名'
  return host + (p.path_pattern || '/')
}

export function backendText(p) {
  const list = p.backends || []
  if (!list.length) return '-'
  return list.map(b => b.url).join('、')
}

export function headersToText(obj) {
  if (!obj) return ''
  return Object.entries(obj).map(([k, v]) => `${k}=${v}`).join('\n')
}

export function textToHeaders(text) {
  const out = {}
  for (const line of (text || '').split('\n')) {
    const s = line.trim()
    if (!s || s.startsWith('#')) continue
    const idx = s.indexOf('=')
    if (idx > 0) out[s.slice(0, idx).trim()] = s.slice(idx + 1).trim()
  }
  return out
}
