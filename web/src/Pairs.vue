<script setup lang="ts">
const rows = defineModel<string[][]>({ required: true })
defineProps<{ title: string; single?: boolean }>()
</script>
<template>
  <div class="stack">
    <div class="row">
      <strong>{{ title }}</strong
      ><button class="small push" @click="rows.push(single ? [''] : ['', ''])">＋ 添加{{ title }}</button>
    </div>
    <div v-for="(pair, i) in rows" :key="i" class="row pair">
      <input v-model="pair[0]" :aria-label="title + (i + 1)" :placeholder="single ? '参数' : '名称'" />
      <input v-if="!single" v-model="pair[1]" :aria-label="title + '值' + (i + 1)" placeholder="值" />
      <button @click="rows.splice(i, 1)" aria-label="删除行">×</button>
    </div>
  </div>
</template>
