<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { PolicyService } from './model'

const props = defineProps<{ services: PolicyService[]; label: string }>()
const filter = ref('')
const query = computed(() => filter.value.trim().toLowerCase())
const devices = computed(() => {
  const groups = new Map<string, PolicyService[]>()
  for (const service of props.services) {
    const tools = query.value
      ? service.tools.filter((t) =>
          [t.path, t.external, t.description].join(' ').toLowerCase().includes(query.value),
        )
      : service.tools
    if (!tools.length && !service.prefix.toLowerCase().includes(query.value)) continue
    if (!groups.has(service.device)) groups.set(service.device, [])
    groups.get(service.device)!.push({ ...service, tools })
  }
  return Array.from(groups, ([name, services]) => ({
    name,
    services,
    count: services.reduce((sum, s) => sum + s.tools.length, 0),
  }))
})

// Searching temporarily opens matches without changing the normal tree.
const normal = reactive(new Map<string, boolean>())
const search = reactive(new Map<string, boolean>())
watch(query, () => search.clear())
const state = computed(() => (query.value ? search : normal))
function opened(key: string) {
  return state.value.get(key) ?? (!!query.value || !key.includes('/'))
}
function expandAll(open: boolean) {
  for (const d of devices.value) {
    state.value.set(d.name, open)
    for (const s of d.services) state.value.set(s.prefix, open)
  }
}
</script>
<template>
  <section class="policyTree" :aria-label="label">
    <div class="row">
      <input type="search" v-model="filter" :aria-label="'搜索' + label" placeholder="搜索设备、服务、工具或别名" />
      <button class="small" @click="expandAll(true)">全部展开</button>
      <button class="small" @click="expandAll(false)">全部收起</button>
    </div>
    <div class="catalog">
      <details v-for="d in devices" :key="d.name" class="deviceNode" :open="opened(d.name)">
        <summary @click.prevent="state.set(d.name, !opened(d.name))">
          <strong>{{ d.name }}</strong>
          <small class="push">{{ d.services.length }} 个服务 · {{ d.count }} 个工具</small>
        </summary>
        <template v-if="opened(d.name)">
          <details v-for="s in d.services" :key="s.prefix" class="serviceNode" :open="opened(s.prefix)">
            <summary @click.prevent="state.set(s.prefix, !opened(s.prefix))">
              <strong>{{ s.name }}</strong>
              <span v-if="!s.online" class="pill off">离线</span>
              <small class="push">{{ s.tools.length }} 个工具</small>
            </summary>
            <div v-if="opened(s.prefix)" class="stack leaves">
              <slot :service="s" />
            </div>
          </details>
        </template>
      </details>
      <small v-if="!devices.length">没有匹配的工具或服务</small>
    </div>
  </section>
</template>
