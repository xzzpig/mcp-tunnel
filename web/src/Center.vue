<script setup lang="ts">
import { computed, ref, onUnmounted, watch } from 'vue'
import { parseConfig, type Config, type Snapshot, type URLCheck } from './model'
import Services from './Services.vue'
import Policies from './Policies.vue'
import Gateway from './Gateway.vue'
import Connect from './Connect.vue'

const props = defineProps<{ snapshot?: Snapshot; sync?: () => Promise<Snapshot>; validateURL: URLCheck }>()
defineEmits(['exit'])
const live = ref<Snapshot>(props.snapshot || { agents: {}, clients: {}, groups: {} })
const relay = ref<Config>(),
  agent = ref<Config>()
const tab = ref(props.snapshot ? 'client' : 'gateway')
const fresh = computed(() => !props.sync && !relay.value && !agent.value)
const setup = ref(true)
const firstDeploy = computed(() => fresh.value && tab.value === 'gateway' && setup.value)
const tasks = [
  ['device', '接入新设备', '创建设备密钥与 Agent 配置'],
  ['service', '添加服务', '为现有设备扩展服务'],
  ['client', '客户端配置', '密钥、访问权限与连接文件'],
  ['group', '虚拟分组', '跨设备组合可访问的服务'],
  ['gateway', '网关设置', '密钥、别名与 OIDC'],
  ['connect', '连接配置', '导出 MCP 客户端文件'],
]
const catalog = computed(() => {
  const agents = { ...live.value.agents }
  for (const name of Object.keys(relay.value?.agents || {})) agents[name] ??= { online: false }
  if (agent.value) agents[agent.value.name] ??= { online: false }
  const clients = { ...live.value.clients },
    groups = { ...live.value.groups }
  for (const [name, c] of Object.entries<Config>(relay.value?.clients || {}))
    clients[name] = { allow: c.allow, pathAuth: !!c.pathAuth }
  for (const [name, allow] of Object.entries<string[]>(relay.value?.groups || {})) groups[name] = { allow }
  return {
    ...live.value,
    agents,
    clients,
    groups,
    aliases: relay.value?.aliases ?? live.value.aliases,
    users: relay.value?.oidc?.users ?? live.value.users,
  }
})
const counts = computed(() => {
  const devices = Object.values(catalog.value.agents)
  const services = devices.flatMap((a) => Object.values(a.services || {}))
  return [
    devices.length + ' 台设备',
    services.length + ' 个服务',
    services.reduce((n, s) => n + (s.Tools?.length || 0), 0) + ' 个工具',
    Object.keys(catalog.value.clients).length + ' 个客户端',
  ]
})
const base = ref(props.validateURL(location.origin, true) || 'https://mcp.example.com')
const kind = ref<'relay' | 'agent'>('relay'),
  source = ref(''),
  error = ref(''),
  importing = ref(false)
const loading = ref(false),
  status = ref(''),
  revision = ref(0)
async function refresh() {
  if (loading.value || !props.sync) return
  loading.value = true
  try {
    live.value = await props.sync()
    status.value = '更新于 ' + new Date().toLocaleTimeString()
  } catch {
    status.value = '同步失败，请检查连接'
  } finally {
    loading.value = false
  }
}
let timer: number | undefined
const tracking = ref(false)
watch(tracking, (on) => {
  clearInterval(timer)
  if (on) {
    refresh()
    timer = window.setInterval(refresh, 5000)
  }
})
onUnmounted(() => clearInterval(timer))
async function read(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (file) source.value = await file.text()
}
function apply() {
  try {
    const parsed = parseConfig(source.value, kind.value)
    if (kind.value === 'agent') {
      agent.value = parsed
      tab.value = 'service'
    } else relay.value = parsed
    revision.value++
    importing.value = false
    source.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
function toggleImport() {
  importing.value = !importing.value
  error.value = source.value = ''
}
function switchTask(key: string) {
  tab.value = key
  tracking.value = false
}
function reset() {
  relay.value = agent.value = undefined
  setup.value = true
  revision.value++
}
</script>
<template>
  <div class="top row">
    <div class="brand">
      <svg><use href="#logo" /></svg>MCP Tunnel
    </div>
    <span class="crumb"> /　配置中心</span>
    <button class="push" @click="$emit('exit')">← {{ sync ? '返回管理台' : '返回登录' }}</button>
  </div>
  <div class="workspace">
    <div class="row summary">
      <div>
        <div class="row">
          <h1>配置中心</h1>
          <span class="pill" :class="{ off: !sync }">{{ sync ? '已连接 Relay' : '本地模式' }}</span>
        </div>
        <small>{{ counts.join('　·　') }}</small>
      </div>
      <div class="row push">
        <small>{{ status }}</small
        ><button v-if="sync" :disabled="loading" @click="refresh">同步目录</button>
        <button
          class="primary"
          @click="toggleImport"
        >
          {{ importing ? '取消导入' : '导入配置' }}
        </button>
      </div>
    </div>
    <div v-if="importing" class="panel stack import">
      <strong>从原始文件合并 · 文件只在本地解析，导入会重置工作区表单</strong>
      <div class="row">
        <select v-model="kind" aria-label="配置类型">
          <option value="relay">Relay YAML / JSON</option>
          <option value="agent">Agent YAML / JSON</option>
        </select>
        <input type="file" @change="read" />
      </div>
      <textarea
        v-model="source"
        rows="6"
        placeholder="粘贴原始配置，不支持 Helm values"
        autocomplete="off"
        spellcheck="false"
      ></textarea>
      <small>完整导出以导入文件为准，重新序列化会移除注释。请先备份文件，勿导入不可信的命令。</small>
      <div class="row">
        <button @click="apply" class="primary">载入本地草稿</button><span class="danger">{{ error }}</span>
      </div>
    </div>
    <div v-if="relay || agent" class="panel row imported">
      <strong>合并基准</strong>{{ relay ? 'Relay' : '' }} {{ agent ? 'Agent · ' + agent.name : ''
      }}<small>仅合并当前任务的变更，不会写入运行中的网关。</small
      ><button class="small push" @click="reset">清除导入并重置</button>
    </div>
    <div class="layout">
      <div class="tasks">
        <button
          v-for="([key, title, desc], i) in tasks"
          :key="key"
          :data-task="key"
          :class="{ selected: key === tab }"
          @click="switchTask(key)"
        >
          <span class="num">0{{ i + 1 }}</span
          ><span
            >{{ title }}<small>{{ desc }}</small></span
          >
        </button>
        <p>每个任务独立导出。切换任务保留表单，退出时清空。</p>
      </div>
      <div :key="revision" class="editor">
        <label v-if="fresh && tab === 'gateway'" class="row summary">
          网关设置
          <select v-model="setup" id="gatewayMode">
            <option :value="true">首次部署 · 生成整套配置</option>
            <option :value="false">编辑网关配置片段</option>
          </select>
        </label>
        <KeepAlive>
          <Services
            v-if="firstDeploy || tab === 'device' || tab === 'service'"
            :key="tab"
            :first-deploy="firstDeploy"
            :creating="tab !== 'service'"
            :catalog="catalog"
            :agent="agent"
            :relay="relay"
            v-model:base="base"
            :validateURL="validateURL"
            v-model:tracking="tracking"
            :online="!!sync"
          />
          <Policies
            v-else-if="tab === 'client' || tab === 'group'"
            :key="tab"
            :group="tab === 'group'"
            :catalog="catalog"
            :relay="relay"
            v-model:base="base"
            :validateURL="validateURL"
          />
          <Gateway
            v-else-if="tab === 'gateway'"
            :catalog="catalog"
            :relay="relay"
            :validateURL="validateURL"
          />
          <Connect v-else :catalog="catalog" v-model:base="base" :validateURL="validateURL" />
        </KeepAlive>
      </div>
    </div>
  </div>
</template>
