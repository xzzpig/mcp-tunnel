<script setup lang="ts">
import { computed, ref } from 'vue'
import Pairs from './Pairs.vue'
import Preview from './Preview.vue'
import {
  check,
  clientFile,
  credential,
  id,
  parseConfig,
  record,
  ruleValid,
  secret,
  serviceId,
  yamlFile,
  type Config,
  type URLCheck,
  type Snapshot,
  type FileResult,
} from './model'
const props = defineProps<{
  creating: boolean
  firstDeploy?: boolean
  agent?: Config
  relay?: Config
  catalog: Snapshot
  online: boolean
  validateURL: URLCheck
}>()
const base = defineModel<string>('base', { required: true }),
  tracking = defineModel<boolean>('tracking')
const device = ref(
  props.creating ? (props.firstDeploy ? 'home' : '') : props.agent?.name || Object.keys(props.catalog.agents)[0] || '',
)
const client = ref('assistant')
const adminKey = ref(secret())
const clientKey = ref(secret())
const token = ref(secret()),
  source = ref(''),
  picked = ref<string[]>([]),
  reference = ref(true),
  file = ref('./.mcp.json'),
  prefix = ref('')
const raw = computed(() => {
  if (!source.value.trim()) return {}
  try {
    return parseConfig(source.value, 'mcp').mcpServers as Config
  } catch {
    return {}
  }
})
async function read(event: Event) {
  const f = (event.target as HTMLInputElement).files?.[0]
  if (f) {
    source.value = await f.text()
    picked.value = []
  }
}
const blank = () => ({
  name: '',
  path: './.mcp.json',
  prefix: '',
  tools: '',
  resources: false,
  prompts: false,
  type: 'http',
  url: '',
  command: '',
  args: [] as string[][],
  cwd: '',
  env: [] as string[][],
  headers: [] as string[][],
  timeout: '',
  startup: 'lazy',
  idleTimeout: '',
  concurrency: 8,
  callbacks: false,
})
const services = ref([blank()])
const current = computed(() => props.catalog.agents[device.value])
const existing = computed(() =>
  !props.creating && props.agent?.name === device.value ? props.agent : undefined,
)
// Preserve the Agent download when the newly deployed device appears in the live catalog.
const known = new Set(Object.keys(props.catalog.agents))
const registered = computed(() => Object.keys(current.value?.services || {}))
function map(rows: string[][]) {
  const entries = Object.fromEntries(rows)
  check(
    rows.every(([k]) => k.trim()) && Object.keys(entries).length === rows.length,
    '请检查空白或重复的键名',
  )
  return entries
}
function validateServer(def: Config) {
  check(record(def), '服务定义应为对象')
  check(
    Object.keys(def).every((k) =>
      ['type', 'command', 'args', 'cwd', 'env', 'url', 'headers', 'tunnel'].includes(k),
    ),
    '复制的服务含不支持的字段，请按 Agent 配置格式调整',
  )
  const type = def.type || (def.command ? 'stdio' : 'http')
  const { startup, idleTimeout } = def.tunnel || {}
  if (startup !== undefined || idleTimeout !== undefined) {
    check(type === 'stdio', '启动方式和空闲回收仅适用于 stdio')
    check(startup === undefined || ['lazy', 'manual', 'eager'].includes(startup), '不支持的启动方式')
    check(
      idleTimeout === undefined || (typeof idleTimeout === 'string' && /^(?:\d+(?:\.\d+)?(?:ms|s|m|h))+$/.test(idleTimeout)),
      '空闲回收时间示例为 5m 或 1h30m',
    )
  }
  if (type === 'stdio') {
    check(
      typeof def.command === 'string' && def.command.trim() && !def.url && !def.headers,
      '请填写 stdio 命令',
    )
    check(
      !def.args || (Array.isArray(def.args) && def.args.every((x: unknown) => typeof x === 'string')),
      '启动参数应为字符串数组',
    )
  } else {
    check(
      ['http', 'sse'].includes(type) &&
        typeof def.url === 'string' &&
        (props.validateURL(def.url, false) || def.url.includes('${')) &&
        !def.command &&
        !def.env &&
        !def.args &&
        !def.cwd,
      '请检查 HTTP / SSE 地址和接入类型',
    )
  }
  for (const pairs of [def.env, def.headers])
    check(
      !pairs || (record(pairs) && Object.values(pairs).every((x) => typeof x === 'string')),
      '环境变量和请求头需要字符串值',
    )
}
const result = computed(() => {
  try {
    const d = device.value
    check(id.test(d) && d !== 'groups', '请输入有效设备名称，groups 是保留名')
    const address = props.validateURL(base.value, true)
    if (props.creating) {
      check(!known.has(d), '此设备已配置，请选择「添加服务」')
      check(address, '请检查网关地址')
      credential(token.value)
    }
    const changes: string[] = []
    const names = new Set([
      ...(props.creating ? [] : registered.value),
      ...Object.keys(existing.value?.mcpServers || {}),
    ])
    const allow: string[] = []
    const inline: Config = {}
    const include: Config[] = []
    function reserve(n: string) {
      check(serviceId.test(n), '服务名称无效或超过 48 个字符')
      check(!names.has(n), '服务已存在或重名 · ' + n)
      names.add(n)
      changes.push('+ ' + d + '/' + n)
    }
    for (const s of services.value) {
      if (!s.name && !s.url && !s.command && !s.tools && !s.resources && !s.prompts && s.type !== 'include') continue
      const name = s.type === 'include' ? s.prefix + s.name : s.name
      reserve(name)
      if (props.firstDeploy) {
        const grants = new Set(s.tools.split(',').map((t) => t.trim()).filter(Boolean))
        if (s.resources) grants.add('@resources')
        if (s.prompts) grants.add('@prompts')
        check(grants.size, '请为 ' + name + ' 指定工具或勾选资源、提示词')
        for (const t of grants) {
          const rule = [d, name, t].join('/')
          check(ruleValid(rule), '请检查工具名 · ' + name)
          allow.push(rule)
        }
      }
      if (s.type === 'include') {
        check(s.path && s.name, '请填写 Agent 文件路径和原服务名')
        include.push({ path: s.path, only: [s.name], ...(s.prefix ? { prefix: s.prefix } : {}) })
        continue
      }
      const def: Config = { type: s.type }
      if (s.type === 'stdio') {
        def.command = s.command
        if (s.args.length) def.args = s.args.map(([v]) => v)
        if (s.env.length) def.env = map(s.env)
        if (s.cwd) def.cwd = s.cwd
      } else {
        def.url = s.url
        if (s.headers.length) def.headers = map(s.headers)
      }
      check(
        Number.isInteger(s.concurrency) && s.concurrency >= 1 && s.concurrency <= 4096,
        '并发数需在 1 到 4096 之间',
      )
      if (s.timeout) check(/^(?:\d+(?:\.\d+)?(?:ms|s|m|h))+$/.test(s.timeout), '超时示例为 30s 或 1m30s')
      if (s.timeout || s.concurrency !== 8 || s.callbacks)
        def.tunnel = { timeout: s.timeout || '2m', concurrency: s.concurrency, callbacks: s.callbacks }
      if (s.type === 'stdio' && (s.startup !== 'lazy' || s.idleTimeout)) {
        def.tunnel = { ...def.tunnel, startup: s.startup }
        if (s.idleTimeout) def.tunnel.idleTimeout = s.idleTimeout
      }
      validateServer(def)
      inline[s.name] = def
    }
    if (source.value.trim()) {
      check(picked.value.length, '请选择需要接入的文件服务')
      for (const n of picked.value) {
        check(Object.hasOwn(raw.value, n) && n !== '*', '请重新选择导入项')
        reserve(prefix.value + n)
        if (!reference.value) {
          validateServer(raw.value[n])
          inline[prefix.value + n] = raw.value[n]
        }
      }
      if (reference.value) {
        check(file.value, '请填写 Agent 上的文件路径')
        include.push({
          path: file.value,
          only: picked.value,
          ...(prefix.value ? { prefix: prefix.value } : {}),
        })
      }
    }
    const files: FileResult[] = []
    if (props.firstDeploy) {
      check(allow.length, '请配置至少一个服务及其访问权限')
      check(id.test(client.value), '请输入有效的客户端名称')
      const relay = {
        listen: '0.0.0.0:3000',
        admin: credential(adminKey.value),
        agents: { [d]: token.value },
        clients: { [client.value]: { token: credential(clientKey.value), allow } },
      }
      files.push(yamlFile('relay', relay, false))
      changes.unshift('设备 · ' + d, '客户端 · ' + client.value)
    } else if (props.creating) {
      const agents = { ...props.relay?.agents, [d]: token.value }
      if (!current.value) files.push(yamlFile('relay', { ...props.relay, agents }, !props.relay))
      changes.unshift('+ 设备 · ' + d)
    }
    const conf: Config = props.creating
      ? { name: d, relay: address, token: token.value }
      : { ...existing.value }
    if (Object.keys(inline).length) conf.mcpServers = { ...conf.mcpServers, ...inline }
    if (include.length) conf.include = [...(conf.include || []), ...include]
    if (props.creating) conf.mcpServers ??= {}
    check(changes.length, '填写服务信息或导入 .mcp.json')
    files.push(yamlFile('agent', conf, !props.creating && !existing.value))
    if (props.firstDeploy && address) {
      files.push(clientFile('标准 MCP JSON', address, '', d, clientKey.value))
      return { files, changes, hint: '先部署 Relay，再启动 Agent。只将 .mcp.json 交给客户端，切勿覆盖 Agent 引用的源文件。' }
    }
    return {
      files,
      changes,
      hint:
        props.creating && current.value
          ? '设备已注册。请核对设备密钥，不能从已生效配置读取。'
          : props.creating
            ? '先部署 Relay 变更，再在设备上启动 Agent。客户端授权需单独配置。'
            : '仅追加新服务。引用文件中的重名情况需在 Agent 上校验。',
    }
  } catch (e) {
    return (e as Error).message
  }
})
</script>
<template>
  <div class="columns">
    <div class="panel stack">
      <h2>{{ firstDeploy ? '首次部署' : creating ? '接入新设备' : '为设备添加服务' }}</h2>
      <template v-if="firstDeploy">
        <small>Relay 监听 0.0.0.0:3000。请限制访问范围，并填写设备与客户端都能访问的地址。</small>
        <label>客户端名称<input v-model.trim="client" /></label>
      </template>
      <template v-if="creating">
        <label>设备名称<input v-model.trim="device" id="newDevice" placeholder="windows-home" /></label>
        <label>Relay 地址<input v-model.trim="base" /></label>
        <details v-if="firstDeploy" class="branch">
          <summary>管理、设备和客户端密钥</summary>
          <div class="stack">
            <small>已在本地随机生成，可替换为各不相同的密钥，每把至少 32 字节。</small>
            <label>管理密钥<input type="password" autocomplete="off" v-model.trim="adminKey" /></label>
            <label>设备密钥<input type="password" autocomplete="off" v-model.trim="token" /></label>
            <label>客户端密钥<input type="password" autocomplete="off" v-model.trim="clientKey" /></label>
          </div>
        </details>
        <label v-else
          >设备密钥
          <div class="row pair">
            <input v-model.trim="token" type="password" autocomplete="off" /><button
              @click="token = secret()"
            >
              重新生成
            </button>
          </div></label
        >
      </template>
      <template v-else>
        <label>选择设备<input v-model.trim="device" list="deviceNames" id="targetDevice" /></label>
        <datalist id="deviceNames">
          <option v-for="(a, n) in catalog.agents" :key="n" :value="n">
            {{ a.online ? '在线' : '离线' }}
          </option>
        </datalist>
        <small
          >{{ existing ? '已导入该设备原始配置' : '未导入匹配的 Agent 文件，仅生成片段' }} · 已注册
          {{ registered.join('、') || '暂无' }}</small
        >
      </template>
      <div class="row">
        <h3>服务配置</h3>
        <button class="small push" @click="services.push(blank())">＋ 添加服务</button>
      </div>
      <small v-if="!firstDeploy">留空可稍后添加，或在下方导入 .mcp.json。</small>
      <div v-for="(s, i) in services" :key="i" class="branch stack">
        <div class="row">
          <strong>服务 {{ i + 1 }}</strong
          ><button class="small push" @click="services.splice(i, 1)">移除</button>
        </div>
        <div class="fields">
          <label>服务名<input v-model.trim="s.name" placeholder="filesystem" /></label>
          <label
            >接入方式<select v-model="s.type">
              <option value="http">Streamable HTTP</option>
              <option value="sse">SSE</option>
              <option value="stdio">stdio</option>
              <option v-if="firstDeploy" value="include">引用 .mcp.json</option>
            </select></label
          >
        </div>
        <template v-if="s.type === 'include'">
          <label>Agent 文件路径<input v-model.trim="s.path" /></label>
          <label>服务名前缀<input v-model.trim="s.prefix" /></label>
          <small>服务名填写文件中的原名。仅引用可信文件，stdio 服务可执行本地命令。</small>
        </template>
        <template v-else-if="s.type === 'stdio'">
          <label>命令<input v-model.trim="s.command" placeholder="npx" /></label>
          <Pairs v-model="s.args" title="参数" single />
          <label>工作目录<input v-model="s.cwd" placeholder="可选" /></label>
          <Pairs v-model="s.env" title="环境变量" />
          <div class="fields">
            <label>启动方式<select v-model="s.startup">
              <option value="lazy">按需启动（默认）</option>
              <option value="eager">常驻发现</option>
              <option value="manual">手动启动</option>
            </select></label>
            <label>空闲回收时间<input v-model.trim="s.idleTimeout" placeholder="20m" /></label>
          </div>
          <small>{{ s.startup === 'lazy' ? '首次列举或调用时发现并缓存目录。' : s.startup === 'manual' ? '需在设备列表中启动后才能使用。' : '保留发现进程，每 45 秒刷新目录。' }}空闲回收会清除进程内状态，进行中的调用和订阅除外。</small>
        </template>
        <template v-else>
          <label>服务地址<input v-model.trim="s.url" placeholder="http://127.0.0.1:8000/mcp" /></label>
          <Pairs v-model="s.headers" title="请求头" />
        </template>
        <template v-if="firstDeploy">
          <label>允许的工具（逗号分隔，* 表示全部工具）<input v-model="s.tools" placeholder="hello, search" /></label>
          <div class="row">
            <label class="check"><input type="checkbox" v-model="s.resources" />资源</label>
            <label class="check"><input type="checkbox" v-model="s.prompts" />提示词</label>
          </div>
        </template>
        <details v-if="s.type !== 'include'">
          <summary>超时、并发与回调</summary>
          <div class="fields">
            <label>超时<input v-model.trim="s.timeout" placeholder="2m" /></label
            ><label>并发数<input type="number" min="1" max="4096" v-model.number="s.concurrency" /></label>
          </div>
          <label class="check"
            ><input type="checkbox" v-model="s.callbacks" />允许可信上游发起客户端回调</label
          >
        </details>
      </div>
      <details v-if="!firstDeploy" class="branch">
        <summary>导入 .mcp.json</summary>
        <div class="stack">
          <input type="file" @change="read" />
          <textarea
            rows="4"
            v-model="source"
            @input="picked = []"
            placeholder="粘贴含 mcpServers 的 JSON"
            autocomplete="off"
          ></textarea>
          <small class="danger" v-if="source && !Object.keys(raw).length">请检查 mcpServers 配置</small>
          <label v-for="(_, n) in raw" :key="n" class="check"
            ><input type="checkbox" v-model="picked" :value="n" />{{ n }}</label
          >
          <label class="check"
            ><input type="checkbox" v-model="reference" />引用 Agent 上的原文件（取消后复制选中定义）</label
          >
          <label v-if="reference">Agent 文件路径<input v-model.trim="file" /></label>
          <label>服务名前缀<input v-model.trim="prefix" /></label>
          <small>仅导入可信来源。stdio 服务可执行本地命令。</small>
        </div>
      </details>
    </div>
    <div class="stack">
      <Preview :result="result" />
      <div class="panel stack">
        <h3>接入检查</h3>
        <template v-if="firstDeploy">
          <strong>Relay 独立版 · Linux / macOS</strong>
          <pre>./mcp-tunnel-relay validate -config relay.yaml
./mcp-tunnel-relay -config relay.yaml</pre>
        </template>
        <label v-if="online" class="check"
          ><input type="checkbox" v-model="tracking" />每 5 秒检查设备连接</label
        >
        <p v-if="online">
          {{
            !current
              ? '等待设备注册'
              : !current.online
                ? '设备未连接'
                : current.syncing
                  ? '正在同步服务'
                  : '设备在线 · ' + registered.length + ' 个服务'
          }}
        </p>
        <strong>Agent 独立版 · Linux / macOS</strong>
        <pre>
./mcp-tunnel-agent validate -config agent.yaml
./mcp-tunnel-agent -config agent.yaml</pre
        >
        <details>
          <summary>完整版启动命令</summary>
          <pre>
mcp-tunnel validate -mode agent -config agent.yaml
mcp-tunnel agent -config agent.yaml</pre
          >
        </details>
        <details>
          <summary>Windows 启动命令</summary>
          <pre>
.\mcp-tunnel-agent.exe validate -config agent.yaml
.\mcp-tunnel-agent.exe -config agent.yaml</pre
          >
          <small>使用完整版时执行下方命令。</small>
          <pre>
.\mcp-tunnel.exe agent -config agent.yaml</pre
          >
        </details>
        <details>
          <summary>Docker 启动命令</summary>
          <pre>
docker run --rm -v "$PWD:/config:ro" ghcr.io/xzzpig/mcp-tunnel:dev agent -config /config/agent.yaml</pre
          >
          <small>只挂载专用配置目录。容器需包含 stdio 命令所需的可执行文件。</small>
        </details>
      </div>
    </div>
  </div>
</template>
