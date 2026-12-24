<script setup lang="ts">
import { computed, ref } from 'vue'
import Preview from './Preview.vue'
import { clientFile, credential, check, id, type Snapshot, type URLCheck } from './model'
const props = defineProps<{ catalog: Snapshot; validateURL: URLCheck }>()
const base = defineModel<string>('base', { required: true })
const client = ref(Object.keys(props.catalog.clients)[0] || 'assistant'),
  scope = ref(''),
  format = ref('Claude Code'),
  key = ref(''),
  pathAuth = ref(false)
const chatgpt = computed(() => format.value === 'ChatGPT')
const scopes = computed(() => [
  ...Object.keys(props.catalog.groups).map((g) => '/groups/' + g),
  ...Object.entries(props.catalog.agents).flatMap(([d, a]) => [
    '/' + d,
    ...Object.keys(a.services || {}).map((s) => '/' + d + '/' + s),
  ]),
])
const result = computed(() => {
  try {
    check(id.test(client.value), '请输入客户端名称')
    check(props.validateURL(base.value, true), '请输入有效网关地址')
    check(!scope.value || scopes.value.includes(scope.value), '请重新选择接入范围')
    if (pathAuth.value) {
      const known = props.catalog.clients[client.value]
      check(!known || known.pathAuth, '该客户端未启用路径认证，请先修改客户端配置并部署')
      return {
        files: [clientFile(format.value, base.value, scope.value, client.value, key.value.trim(), true)],
        changes: [format.value + ' · /access/••••/mcp' + scope.value],
        hint: (chatgpt.value ? '选择「无需身份验证」，粘贴文件内的 HTTPS 地址。' : '') + '请勿公开含密钥的链接。',
      }
    }
    const codex = format.value === 'Codex'
    const token = codex ? '' : key.value.trim()
    if (token) credential(token)
    return {
      files: [clientFile(format.value, base.value, scope.value, client.value, token)],
      changes: [base.value.replace(/\/+$/, '') + '/mcp' + scope.value],
      hint: token
        ? '文件含手动填写的客户端密钥。'
        : '请设置 MCP_TUNNEL_TOKEN，或按客户端支持的格式替换占位符。',
    }
  } catch (e) {
    return (e as Error).message
  }
})
</script>
<template>
  <div class="columns">
    <div class="panel stack">
      <h2>导出连接配置</h2>
      <label>网关地址<input v-model.trim="base" /></label>
      <label>客户端名称<input v-model.trim="client" list="clientNames" /></label>
      <datalist id="clientNames">
        <option v-for="(_, name) in catalog.clients" :key="name">{{ name }}</option>
      </datalist>
      <label
        >接入范围<select v-model="scope">
          <option value="">全部已授权服务</option>
          <option v-for="s in scopes" :key="s" :value="s">/mcp{{ s }}</option>
        </select></label
      >
      <label
        >目标客户端<select id="connectFormat" v-model="format" @change="pathAuth = chatgpt">
          <option v-for="f in ['Claude Code', 'Cursor', 'VS Code', 'Codex', 'ChatGPT', '标准 MCP JSON']" :key="f">
            {{ f }}
          </option>
        </select></label
      >
      <label>认证方式<select id="connectAuth" v-model="pathAuth" :disabled="chatgpt">
        <option :value="false">Bearer</option>
        <option :value="true">路径认证</option>
      </select></label>
      <label v-if="pathAuth || format !== 'Codex'">客户端密钥{{ pathAuth ? '' : '（留空使用环境变量）' }}
        <input type="password" autocomplete="off" v-model="key" />
      </label>
      <small v-if="pathAuth" class="warn">
        请使用已启用路径认证的客户端密钥。入口范围不会缩减密钥权限，链接泄露后请轮换密钥。
      </small>
      <small v-else>选择名称不会读取原密钥。实际权限取决于使用的令牌。请合并到已有客户端文件。</small>
    </div>
    <Preview :result="result" />
  </div>
</template>
