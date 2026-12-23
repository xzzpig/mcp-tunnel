<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import {
  check,
  credential,
  id,
  record,
  ruleValid,
  secret,
  serviceId,
  toolId,
  yamlFile,
  type Config,
  type Snapshot,
  type URLCheck,
} from './model'
import Preview from './Preview.vue'
const props = defineProps<{ catalog: Snapshot; relay?: Config; validateURL: URLCheck }>()
const mode = ref('alias'),
  target = ref(''),
  value = ref(''),
  key = ref(secret()),
  remove = ref(false)
const original = props.relay?.oidc ?? props.catalog.oidc ?? {}
const issuer = ref(original.issuer || ''),
  audience = ref(original.audience || ''),
  pub = ref(original.public || '')
const listen = ref(props.relay?.listen || props.catalog.listen || '127.0.0.1:3000')
const users = ref(JSON.stringify(props.relay?.oidc?.users ?? props.catalog.users ?? {}, null, 2))
const targets = computed(() => {
  const c = props.catalog
  if (mode.value === 'alias')
    return [
      ...new Set([
        ...Object.keys(c.aliases || {}),
        ...Object.entries(c.agents).flatMap(([d, a]) =>
          Object.entries(a.services || {}).flatMap(([s, v]) =>
            (v.Tools || []).map((t) => d + '/' + s + '/' + t.name),
          ),
        ),
      ]),
    ]
  return Object.keys(mode.value === 'agents' ? c.agents : mode.value === 'groups' ? c.groups : c.clients)
})
watch(mode, () => {
  target.value = ''
  value.value = ''
  key.value = secret()
  remove.value = false
})
watch(target, (n) => {
  value.value = props.catalog.aliases?.[n] || ''
})
const result = computed(() => {
  try {
    const base = props.relay,
      field = mode.value,
      t = target.value
    const out: Config = { ...base }
    const changes: string[] = []
    if (field === 'alias') {
      const [d, s, n, ...rest] = t.split('/')
      check(
        d && s && n && !rest.length && d !== 'groups' && id.test(d) && serviceId.test(s) && toolId.test(n),
        '请选择完整工具路径',
      )
      const a = { ...out.aliases }
      if (remove.value) {
        check(base && Object.hasOwn(a, t), '删除需要导入包含此别名的 Relay 文件')
        delete a[t]
        changes.push('− ' + t)
      } else {
        check(toolId.test(value.value), '请填写合法工具别名')
        a[t] = value.value
        changes.push(t + ' → ' + value.value)
      }
      out.aliases = a
    } else if (field === 'listen') {
      check(/:\d+$/.test(listen.value), '监听地址需要端口号')
      out.listen = listen.value
      changes.push('监听地址 → ' + listen.value + '（需重启）')
    } else if (field === 'oidc') {
      check(
        props.validateURL(issuer.value, true) && props.validateURL(pub.value, true) && audience.value,
        '请填写 issuer、public 和 audience',
      )
      let map
      try {
        map = JSON.parse(users.value)
      } catch {
        throw Error('请检查 OIDC 授权 JSON')
      }
      check(
        record(map) &&
          Object.values(map).every(
            (v) => Array.isArray(v) && v.every((x) => typeof x === 'string' && ruleValid(x)),
          ),
        '用户授权应为 sub 到权限数组的映射',
      )
      out.oidc = { issuer: issuer.value, public: pub.value, audience: audience.value, users: map }
      changes.push('更新 OIDC · ' + Object.keys(map).length + ' 名用户')
    } else if (field === 'admin') {
      out.admin = credential(key.value)
      changes.push('更新管理密钥，生效后需重新登录')
    } else {
      check(t && targets.value.includes(t), '请选择要修改的条目')
      if (field === 'agents' && !remove.value) {
        out.agents = { ...out.agents, [t]: credential(key.value) }
        changes.push('更换设备密钥 · ' + t + '，请同步修改 Agent token')
      } else {
        check(base && Object.hasOwn(base[field] || {}, t), '删除需要先导入包含此项的原始 Relay 文件')
        out[field] = { ...base[field] }
        delete out[field][t]
        changes.push('− ' + field + ' / ' + t)
      }
    }
    return {
      files: [yamlFile('relay', out, !base)],
      changes,
      hint: '请先校验再部署。删除条目不会自动清理关联权限或别名。',
    }
  } catch (e) {
    return (e as Error).message
  }
})
</script>
<template>
  <div class="columns">
    <div class="panel stack">
      <h2>网关设置</h2>
      <label
        >配置项<select v-model="mode" id="setting">
          <option value="alias">工具别名</option>
          <option value="listen">监听地址</option>
          <option value="oidc">OIDC 与用户授权</option>
          <option value="admin">更换管理密钥</option>
          <option value="agents">设备密钥与移除</option>
          <option value="clients">移除客户端</option>
          <option value="groups">移除分组</option>
        </select></label
      >
      <template v-if="mode === 'alias'">
        <label>工具原名<input list="toolPaths" v-model.trim="target" placeholder="设备/服务/原名" /></label>
        <datalist id="toolPaths">
          <option v-for="t in targets" :key="t">{{ t }}</option>
        </datalist>
        <label v-if="!remove">对外别名<input v-model.trim="value" /></label>
        <label class="check"><input type="checkbox" v-model="remove" />删除此别名</label>
      </template>
      <label v-else-if="mode === 'listen'">监听地址<input v-model.trim="listen" /></label>
      <template v-else-if="mode === 'oidc'">
        <label>Issuer<input v-model.trim="issuer" /></label
        ><label>Audience<input v-model.trim="audience" /></label>
        <label>公开地址<input v-model.trim="pub" /></label>
        <label>按用户 sub 授权（JSON）<textarea v-model="users" rows="7"></textarea></label>
      </template>
      <template v-else>
        <label v-if="mode !== 'admin'"
          >选择条目<select v-model="target">
            <option value="">请选择</option>
            <option v-for="t in targets" :key="t">{{ t }}</option>
          </select></label
        >
        <label v-if="mode === 'agents'" class="check"
          ><input type="checkbox" v-model="remove" />移除此设备</label
        >
        <label v-if="mode === 'admin' || (mode === 'agents' && !remove)"
          >新密钥
          <div class="row pair">
            <input type="password" autocomplete="off" v-model.trim="key" /><button @click="key = secret()">
              重新生成
            </button>
          </div></label
        >
      </template>
    </div>
    <Preview :result="result" />
  </div>
</template>
