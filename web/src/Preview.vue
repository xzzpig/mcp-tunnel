<script setup lang="ts">
import { ref, watch } from 'vue'
import type { Result, FileResult } from './model'
const props = defineProps<{ result: Result | string }>()
const visible = ref(false),
  feedback = ref('')
watch(
  () => props.result,
  () => {
    feedback.value = ''
    visible.value = false
  },
)
async function copy(f: FileResult) {
  try {
    await navigator.clipboard.writeText(f.text)
    feedback.value = '已复制 ' + f.name
  } catch {
    visible.value = true
    feedback.value = '剪贴板不可用，请手动复制'
  }
}
function download(f: FileResult) {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([f.text], { type: 'text/plain;charset=utf-8' }))
  a.download = f.name
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}
</script>
<template>
  <div class="panel preview">
    <div class="row">
      <h2>变更预览</h2>
      <small class="push">仅本地草稿</small>
    </div>
    <p v-if="typeof result === 'string'" class="hint" role="status">{{ result }}</p>
    <template v-else>
      <div class="changes">
        <code v-for="change in result.changes" :key="change">{{ change }}</code>
      </div>
      <p v-if="result.hint" class="hint">{{ result.hint }}</p>
      <small v-if="result.files.some((f) => f.partial)" class="warn"
        >片段仅供合并，请勿直接覆盖原文件。</small
      >
      <div class="row">
        <button class="small" @click="visible = !visible">{{ visible ? '隐藏内容' : '查看明文' }}</button
        ><small role="status">{{ feedback }}</small>
      </div>
      <div v-for="file in result.files" :key="file.name" class="artifact">
        <div class="row">
          <strong>{{ file.name }}</strong
          ><small>{{ file.partial ? '片段' : '完整文件' }}</small>
          <button class="small push" @click="copy(file)">复制</button
          ><button class="small" @click="download(file)">下载</button>
        </div>
        <pre v-if="visible" :data-file="file.name">{{ file.text }}</pre>
      </div>
      <small>文件可能包含密钥。导出前核对变更，离开配置中心会清空草稿。</small>
    </template>
  </div>
</template>
