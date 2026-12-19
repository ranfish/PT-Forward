<template>
  <!-- §59.728: 发布推种分类/标签配置区（一种多站/一站多种 toolbar 共用）——
       本页面发布的种子推种时携带；localStorage 页面记忆（对齐 §59.166 机制）。
       qB: Category+Tags；TR: buildTRLabels 合并 labels。空=零标（现状）。 -->
  <span class="push-tag-config" :title="t('publish.pushTagHint')">
    <a-select
      v-model:value="category"
      mode="tags"
      :max-count="1"
      :placeholder="t('publish.pushCategory')"
      :options="categoryOptions"
      style="min-width: 120px"
      size="small"
      allow-clear
      @change="persist"
    />
    <a-select
      v-model:value="tags"
      mode="tags"
      :placeholder="t('publish.pushTags')"
      style="min-width: 160px; margin-left: 8px"
      size="small"
      allow-clear
      @change="persist"
    />
  </span>
</template>

<script setup lang="ts">
// §59.728: 推种分类/标签（页面级——发布请求透传→AutoReseed 推种携带）。
import { ref, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import client from '@/api/client'
import type { ApiResponse } from '@/api/types'

const props = defineProps<{ storageKey: string; clientId?: number }>()
const { t } = useI18n()

const category = ref<string[]>([])
const tags = ref<string[]>([])
const categoryOptions = ref<{ value: string; label: string }[]>([])

function persist() {
  localStorage.setItem(
    props.storageKey,
    JSON.stringify({ category: category.value[0] || '', tags: tags.value }),
  )
}

function restore() {
  try {
    const raw = localStorage.getItem(props.storageKey)
    if (raw) {
      const v = JSON.parse(raw) as { category?: string; tags?: string[] }
      category.value = v.category ? [v.category] : []
      tags.value = v.tags || []
    }
  } catch {
    /* 坏 JSON 按空（§59.28 G 语义） */
  }
}

// 分类下拉源（qB CategoryMap / TR 空退化纯输入）
async function loadCategories() {
  if (!props.clientId) return
  try {
    const res = await client.get<ApiResponse<{ categories: string[] }>>('/downloads/categories', {
      params: { client_id: props.clientId },
    })
    categoryOptions.value = (res.data.data.categories || []).map((c: string) => ({ value: c, label: c }))
  } catch {
    categoryOptions.value = []
  }
}

// §59.752/V-1962-04: immediate 首载（PublishTorrents setup 即以持久化
// client 初始化 selectedClient——挂载时 clientId 已存在·watch 不触发
// → 分类下拉恒空零请求）。
watch(() => props.clientId, loadCategories, { immediate: true })

onMounted(() => {
  restore()
})

// 暴露给父组件：提交时读取
function getPayload(): { pushCategory: string; pushTags: string[] } {
  return { pushCategory: category.value[0] || '', pushTags: tags.value.filter(Boolean) }
}
defineExpose({ getPayload })
</script>

<style scoped>
.push-tag-config {
  display: inline-flex;
  align-items: center;
  margin-left: 12px;
}
</style>
