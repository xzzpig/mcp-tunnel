<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Preview from './Preview.vue'
import {
  check,
  clientFile,
  credential,
  id,
  permits,
  ruleValid,
  secret,
  signedDiff,
  toolId,
  yamlFile,
  type Config,
  type Snapshot,
  type URLCheck,
  type FileResult,
} from './model'
const props = defineProps<{ catalog: Snapshot; group: boolean; relay?: Config; validateURL: URLCheck }>()
const base = defineModel<string>('base', { required: true })
const editing = ref(''),
  name = ref(''),
  token = ref(secret()),
  rotate = ref(false)
const format = ref('标准 MCP JSON')
const client = ref(''),
  template = ref(''),
  filter = ref(''),
  rules = ref<string[]>([]),
  manual = ref(''),
  bad = ref('')
const title = props.group ? '分组' : '客户端'
const entries = computed(() => (props.group ? props.catalog.groups : props.catalog.clients))
const initial = ref<string[]>([])
function select() {
  name.value = editing.value
  initial.value = [...(entries.value[editing.value]?.allow || [])]
  rules.value = [...initial.value]
  token.value = secret()
  rotate.value = false
  template.value = ''
}
function inherit() {
  const c = props.catalog.clients[template.value]
  if (c) rules.value = [...(c.allow || [])]
}
function add() {
  const value = manual.value.trim()
  if (!ruleValid(value)) {
    bad.value = '规则格式为 设备/服务/工具'
    return
  }
  if (!rules.value.includes(value)) rules.value.push(value)
  manual.value = bad.value = ''
}
function toggle(paths: string[]) {
  const set = new Set(rules.value)
  const remove = paths.every((x) => set.has(x))
  for (const p of paths)
    if (remove) set.delete(p)
    else set.add(p)
  rules.value = [...set]
}
const services = computed(() =>
  Object.entries(props.catalog.agents).flatMap(([d, a]) =>
    Object.entries(a.services || {}).map(([s, c]) => {
      const prefix = d + '/' + s + '/'
      return {
        prefix,
        online: a.online && c.Status === 'online',
        tools: (c.Tools || [])
          .filter((t) => toolId.test(t.name))
          .map((t) => ({
            ...t,
            path: prefix + t.name,
            alias: props.catalog.aliases?.[prefix + t.name] || t.name,
          })),
      }
    }),
  ),
)
const visible = computed(() =>
  services.value
    .map((s) => ({
      ...s,
      tools: s.tools.filter((t) =>
        [t.path, t.alias, t.description].join(' ').toLowerCase().includes(filter.value.toLowerCase()),
      ),
    }))
    .filter((s) => s.tools.length || s.prefix.toLowerCase().includes(filter.value.toLowerCase())),
)
const effective = computed(() =>
  services.value
    .filter((s) => s.online)
    .flatMap((s) => s.tools)
    .filter(
      (t) =>
        permits(rules.value, t.path) &&
        (!props.group ||
          !client.value ||
          permits(props.catalog.clients[client.value]?.allow || [], t.path)),
    )
    .map((t) => t.path.split('/').slice(0, 2).concat(t.alias).join('__')),
)
const result = computed(() => {
  try {
    const key = name.value
    check(id.test(key), '请输入有效的' + title + '名称（1–48 位字母、数字、点或短横线）')
    check(editing.value || !Object.hasOwn(entries.value, key), title + '已存在，请从上方选择编辑')
    const field = props.group ? 'groups' : 'clients'
    const original = props.relay?.[field]
    const allow = rules.value
    check(allow.every(ruleValid), '请检查授权规则')
    const changes = [
      (editing.value ? '修改 ' : '新增 ') + title + ' · ' + key,
      ...signedDiff(initial.value, allow),
    ]
    if (!allow.length) changes.push('无授权，无法访问工具或资源')
    const issue = !props.group && (!editing.value || rotate.value)
    if (rotate.value) changes.push('更换密钥，旧密钥将失效')
    const entry = props.group
      ? allow
      : { ...original?.[key], allow, ...(issue ? { token: credential(token.value) } : {}) }
    const complete = !!props.relay && (!editing.value || Object.hasOwn(original || {}, key))
    const output = complete
      ? { ...props.relay, [field]: { ...original, [key]: entry } }
      : { [field]: { [key]: entry } }
    const files: FileResult[] = [yamlFile('relay', output, !complete)]
    if (issue) {
      check(props.validateURL(base.value, true), '请检查网关地址')
      files.push(clientFile(format.value, base.value, '', key, token.value))
    }
    return {
      files,
      changes,
      hint: props.group
        ? '分组只过滤已有权限。客户端仍需单独授权。'
        : issue
          ? format.value === 'Codex'
            ? '请将新客户端密钥设置到 MCP_TUNNEL_TOKEN。'
            : '请将客户端文件交给对应用户。'
          : '保留原 token，仅替换 allow 列表。',
    }
  } catch (e) {
    return (e as Error).message
  }
})
watch(rotate, () => (token.value = secret()))
</script>
<template>
  <div class="columns">
    <div class="panel stack">
      <h2>{{ group ? '虚拟分组' : '客户端权限' }}</h2>
      <div class="fields">
        <label
          >操作<select v-model="editing" @change="select" id="editPolicy">
            <option value="">新建{{ title }}</option>
            <option v-for="(_, n) in entries" :key="n" :value="n">编辑 · {{ n }}</option>
          </select></label
        >
        <label
          >{{ title }}名称<input
            id="policyName"
            v-model.trim="name"
            :disabled="!!editing"
            :placeholder="group ? 'development' : 'claude-code'"
        /></label>
      </div>
      <label v-if="!group && editing" class="check"
        ><input type="checkbox" v-model="rotate" />更换客户端密钥</label
      >
      <template v-if="!group && (!editing || rotate)">
        <label
          >客户端格式<select v-model="format">
            <option>标准 MCP JSON</option>
            <option>Claude Code</option>
            <option>Cursor</option>
            <option>VS Code</option>
            <option>Codex</option>
          </select></label
        >
        <label>网关地址<input v-model.trim="base" /></label>
        <label
          >客户端密钥
          <div class="row pair">
            <input v-model.trim="token" type="password" autocomplete="off" /><button
              @click="token = secret()"
            >
              重新生成
            </button>
          </div></label
        >
      </template>
      <label
        >复制权限<select id="copyPolicy" v-model="template" @change="inherit">
          <option value="">选择现有客户端，仅复制规则</option>
          <option v-for="(_, key) in catalog.clients" :key="key">{{ key }}</option>
        </select></label
      >
      <div class="row">
        <h3>访问权限</h3>
        <small class="push">已选 {{ rules.length }} 条规则</small>
      </div>
      <input type="search" v-model="filter" placeholder="搜索设备、服务、工具或别名" />
      <small>勾选工具只授权原名。通配符包含未来工具，不包含资源或提示词。</small>
      <div v-for="s in visible" :key="s.prefix" class="branch stack">
        <div class="row">
          <strong>{{ s.prefix.slice(0, -1) }}</strong
          ><span class="pill" :class="{ off: !s.online }">{{ s.online ? '在线' : '离线' }}</span>
          <button v-if="s.tools.length" class="small push" @click="toggle(s.tools.map((t) => t.path))">
            切换当前 {{ s.tools.length }} 项
          </button>
        </div>
        <div class="row">
          <label
            v-for="(label, suffix) in { '*': '全部及未来工具', '@resources': '资源', '@prompts': '提示词' }"
            :key="suffix"
            class="check"
            ><input type="checkbox" v-model="rules" :value="s.prefix + suffix" />{{ label }}</label
          >
        </div>
        <div v-for="t in s.tools" :key="t.path" class="tool">
          <label class="check"
            ><input type="checkbox" :value="t.path" v-model="rules" />{{ t.name
            }}{{ t.name === t.alias ? '' : ' → ' + t.alias }}</label
          >
          <details>
            <summary>详情</summary>
            <p>{{ t.description }}</p>
            <pre>{{ JSON.stringify(t.inputSchema, null, 2) }}</pre>
          </details>
        </div>
      </div>
      <small v-if="Object.values(catalog.agents).some((a) => !a.online)"
        >离线设备 ·
        {{
          Object.keys(catalog.agents)
            .filter((d) => !catalog.agents[d].online)
            .join('、')
        }}</small
      >
      <small v-if="!visible.length">没有匹配的在线目录，可手动添加规则。离线设备的原有规则仍会保留。</small>
      <div class="row pair">
        <input v-model="manual" placeholder="设备/服务/工具" @keydown.enter.prevent="add" /><button
          @click="add"
        >
          添加规则
        </button>
      </div>
      <small class="danger">{{ bad }}</small>
      <div class="row">
        <button
          v-for="r in rules"
          :key="r"
          class="small chip"
          @click="rules = rules.filter((x) => x !== r)"
        >
          {{ r }} ×
        </button>
      </div>
    </div>
    <div class="stack">
      <Preview :result="result" />
      <div class="panel stack">
        <h3>在线工具预览 · {{ effective.length }}</h3>
        <label v-if="group"
          >与客户端授权取交集<select v-model="client">
            <option value="">仅查看分组范围</option>
            <option v-for="(_, key) in catalog.clients" :key="key">{{ key }}</option>
          </select></label
        >
        <small v-if="new Set(effective).size !== effective.length" class="danger"
          >存在工具名称冲突，请调整别名或权限。</small
        >
        <code v-for="(n, i) in effective" :key="i"
          >{{ n }} {{ n.length > 128 ? '（名称过长，将被跳过）' : '' }}</code
        >
      </div>
    </div>
  </div>
</template>
