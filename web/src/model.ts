import { parseDocument, stringify } from 'yaml'

export type Tool = { name: string; description?: string; inputSchema?: unknown }
export type PolicyService = {
  device: string
  name: string
  prefix: string
  online: boolean
  tools: (Tool & { path: string; alias: string; external: string })[]
}
export type Device = {
  online: boolean
  syncing?: boolean
  services?: Record<string, { Status: string; Tools?: Tool[] }>
}
export type Rules = Record<string, string[]>
export type Snapshot = {
  listen?: string
  oidc?: Record<string, string>
  agents: Record<string, Device>
  aliases?: Record<string, string>
  clients: Record<string, { allow?: string[]; pathAuth?: boolean }>
  groups: Record<string, { allow?: string[] }>
  users?: Rules
}
export type Config = Record<string, any>
export type FileResult = { name: string; text: string; partial?: boolean }
export type Result = { files: FileResult[]; changes: string[]; hint?: string }
export type URLCheck = (value: string, relay: boolean) => string | undefined
export const id = /^[A-Za-z0-9][A-Za-z0-9.-]{0,47}$/
export const serviceId = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}$/
export const toolId = /^[A-Za-z0-9_.-]{1,128}$/
export const secret = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(32)), (v) => v.toString(16).padStart(2, '0')).join('')
export const record = (x: unknown): x is Config => !!x && typeof x === 'object' && !Array.isArray(x)
export function check(ok: unknown, message: string): asserts ok {
  if (!ok) throw Error(message)
}
export function credential(v: string) {
  check(new TextEncoder().encode(v).length >= 32 && !/[\r\n]/.test(v), '密钥至少需要 32 字节，且不能含换行')
  return v
}
export function parseConfig(text: string, kind: 'relay' | 'agent' | 'mcp'): Config {
  const doc = parseDocument(text, { prettyErrors: false })
  check(!doc.errors.length && !doc.warnings.length, '请检查 YAML / JSON 格式、缩进和重复字段')
  const value = doc.toJS({ maxAliasCount: 20 })
  check(record(value), '配置必须是对象')
  if (kind === 'mcp') {
    check(record(value.mcpServers), '未找到 mcpServers 对象')
    return value
  }
  if (kind === 'relay') {
    check(
      typeof value.admin === 'string' && value.admin && !value.name,
      '请导入包含 admin 的原始 Relay 文件',
    )
    for (const field of ['clients', 'agents', 'aliases', 'groups', 'oidc'])
      check(value[field] == null || record(value[field]), field + ' 必须是对象')
    for (const c of Object.values(value.clients || {}))
      check(
        record(c) &&
          typeof c.token === 'string' &&
          (c.pathAuth === undefined || typeof c.pathAuth === 'boolean') &&
          (!c.pathAuth || pathTokenValid(c.token)) &&
          (!c.allow ||
            (Array.isArray(c.allow) &&
              c.allow.every((x: unknown) => typeof x === 'string' && ruleValid(x)))),
        '客户端配置格式错误',
      )
    for (const map of [value.groups, value.oidc?.users])
      check(
        !map ||
          (record(map) &&
            Object.values(map).every((a) => Array.isArray(a) && a.every((x) => typeof x === 'string'))),
        '授权列表格式错误',
      )
  } else {
    check(
      id.test(value.name || '') &&
        typeof value.token === 'string' &&
        typeof value.relay === 'string' &&
        !value.admin,
      '请导入包含 name、token 和 relay 的 Agent 文件',
    )
    check(
      (!value.mcpServers || record(value.mcpServers)) && (!value.include || Array.isArray(value.include)),
      'Agent 服务结构无效',
    )
  }
  return value
}
const pathTokenPattern = /^[A-Za-z0-9_-]{32,128}$/
export function pathTokenValid(token: string) {
  return pathTokenPattern.test(token) || /^\$\{[A-Za-z_][A-Za-z0-9_]*\}$/.test(token)
}
export function pathFile(base: string, scope: string, key: string): FileResult {
  check(/^https:\/\//i.test(base), '请先填写公网 HTTPS 网关地址')
  check(pathTokenPattern.test(key), '请输入客户端密钥（32–128 位字母、数字、下划线或短横线）')
  return { name: 'chatgpt-url.txt', text: base.replace(/\/+$/, '') + '/access/' + key + '/mcp' + scope }
}
export function yamlFile(role: string, value: Config, partial: boolean): FileResult {
  if (role === 'relay' && !partial) {
    const keys = [
      value.admin,
      ...Object.values(value.agents || {}),
      ...Object.values<Config>(value.clients || {}).map((c) => c.token),
    ]
    check(
      keys.every(
        (k) => typeof k === 'string' && (k.includes('${') || new TextEncoder().encode(k).length >= 32),
      ),
      '原始密钥格式错误',
    )
    check(new Set(keys).size === keys.length, '管理、设备与客户端的密钥不能重复')
  }
  return {
    name: role + (partial ? '.patch' : '') + '.yaml',
    partial,
    text: stringify(value, { lineWidth: 0, defaultStringType: 'QUOTE_DOUBLE', defaultKeyType: 'PLAIN' }),
  }
}
export function ruleValid(rule: string) {
  const p = rule.split('/')
  return (
    p.length === 3 &&
    (p[0] === '*' || id.test(p[0])) &&
    (p[1] === '*' || serviceId.test(p[1])) &&
    (toolId.test(p[2]) || ['*', '@resources', '@prompts'].includes(p[2]))
  )
}
export function permits(rules: string[], path: string) {
  const target = path.split('/')
  return rules.some((r) =>
    r.split('/').every((n, i) => n === target[i] || (n === '*' && !target[i].startsWith('@'))),
  )
}
export function signedDiff(before: string[], after: string[]) {
  return [
    ...before.filter((v) => !after.includes(v)).map((x) => '− ' + x),
    ...after.filter((v) => !before.includes(v)).map((x) => '+ ' + x),
  ]
}
export function clientFile(
  format: string,
  base: string,
  scope: string,
  name: string,
  key: string,
  pathAuth = false,
): FileResult {
  const link = pathAuth ? pathFile(base, scope, key) : undefined
  if (format === 'ChatGPT' && link) return link
  const url = link?.text ?? base.replace(/\/+$/, '') + '/mcp' + scope
  if (format === 'Codex') {
    return {
      name: 'config.toml',
      partial: true,
      text:
        '[mcp_servers.' +
        JSON.stringify(name) +
        ']\nurl = ' +
        JSON.stringify(url) +
        (pathAuth ? '\n' : '\nbearer_token_env_var = "MCP_TUNNEL_TOKEN"\n'),
    }
  }
  const env = format === 'VS Code' ? '${env:MCP_TUNNEL_TOKEN}' : '${MCP_TUNNEL_TOKEN}'
  const server = { type: 'http', url, headers: pathAuth ? undefined : { Authorization: 'Bearer ' + (key || env) } }
  const vscode = format === 'VS Code'
  return {
    name: vscode ? 'mcp.json' : '.mcp.json',
    text: JSON.stringify({ [vscode ? 'servers' : 'mcpServers']: { [name]: server } }, null, 2),
  }
}
