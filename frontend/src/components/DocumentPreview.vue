<script setup>
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { PinFileSnapshot, PreviewURL, cachedPreviewDocumentURL } from '../api'
import { DOCUMENT_LIMITS, readDocumentBytes } from '../documentPreview'
import { createPreviewLease } from '../player/preview-lease'
import { useReaderChrome } from '../player/reader-chrome'

const props = defineProps({ account: Object, file: Object, kind: String })
const readerChrome = useReaderChrome()
const renderers = {
  pdf: defineAsyncComponent(() => import('./PdfPreview.vue')),
  docx: defineAsyncComponent(() => import('./DocxPreview.vue')),
  xlsx: defineAsyncComponent(() => import('./SpreadsheetPreview.vue')),
  pptx: defineAsyncComponent(() => import('./PptxPreview.vue')),
}
const renderer = computed(() => renderers[props.kind])
const loading = ref(true)
const error = ref('')
const url = ref('')
const bytes = shallowRef(null)
const controller = new AbortController()
let disposed = false
let lease = null

async function load() {
  lease?.dispose()
  const requestLease = createPreviewLease()
  lease = requestLease
  loading.value = true
  error.value = ''
  try {
    const limit = DOCUMENT_LIMITS[props.kind]
    if (!limit) throw new Error('不支持此文档格式')
    if (props.file.size > limit) throw new Error('文档过大，请下载到本地查看')
    await PinFileSnapshot(props.account.user_id, props.account.drive_id, props.file)
    if (disposed) return
    let source
    if (props.kind !== 'pdf' && props.file.size <= 64 * 1024 * 1024) {
      try { source = await cachedPreviewDocumentURL(props.account.user_id, props.account.drive_id, props.file) }
      catch { /* 缓存不可用时仍可直接预览。 */ }
    }
    if (disposed) return
    if (!source) source = await PreviewURL(props.account.user_id, props.account.drive_id, props.file.file_id)
    requestLease.replace(source)
    if (disposed) return
    if (props.kind === 'pdf') url.value = source
    else {
      bytes.value = await readDocumentBytes(source, limit, controller.signal)
      requestLease.dispose()
    }
  } catch (cause) {
    requestLease.dispose()
    if (!disposed) error.value = String(cause?.message || cause)
  } finally {
    if (!disposed) loading.value = false
  }
}

watch(error, (msg) => { if (msg) readerChrome?.show() })
onMounted(load)
onBeforeUnmount(() => { disposed = true; controller.abort(); lease?.dispose() })
</script>

<template>
  <div class="document-preview">
    <div v-if="loading" class="document-state" role="status" @click="readerChrome?.toggle()"><span class="spin"></span><span>正在打开文档…</span></div>
    <div v-else-if="error" class="document-state" role="alert" @click="readerChrome?.show()"><span>{{ error }}</span><button class="btn sm" @click.stop="load">重试</button></div>
    <component :is="renderer" v-else :url="url" :bytes="bytes" :file="file" />
  </div>
</template>

<style scoped>
.document-preview { flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; background: var(--bg-base); }
.document-state { flex: 1; display: flex; align-items: center; justify-content: center; gap: 12px; color: var(--text-secondary); font-size: 13px; }
</style>
