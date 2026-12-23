<script setup>
import { ref, onMounted } from 'vue'
import Modal from './Modal.vue'
import { ListFileVersions, SaveFileVersion, formatBytes } from '../api'

const props = defineProps({ file: { type: Object, required: true }, user: String, drive: String })
const emit = defineEmits(['close', 'toast'])
const entries = ref([])
const pending = ref('')
const error = ref('')
const loading = ref(false)
async function load() {
  if (pending.value || loading.value) return
  loading.value = true
  error.value = ''
  entries.value = []
  try { entries.value = await ListFileVersions(props.user, props.drive, props.file.file_id) || [] }
  catch (e) { error.value = '无法读取历史版本，请检查版本保留设置和读取权限。' + String(e?.message || e) }
  finally { loading.value = false }
}
async function save(item) {
  if (pending.value || item.current || item.deleted) return
  pending.value = item.id
  error.value = ''
  try {
    const path = await SaveFileVersion(props.user, props.drive, props.file.file_id, item.id, props.file.name)
    if (path) emit('toast', '历史版本已另存到 ' + path, 'success')
  } catch (e) { error.value = '另存未完成。' + String(e?.message || e) }
  finally { pending.value = '' }
}
onMounted(load)
</script>

<template>
  <Modal title="历史版本" width="640px" @close="emit('close')">
    <strong class="version-name">{{ file.name }}</strong>
    <p class="hint">仅列出服务商返回的版本。另存到本地会新建文件，网盘原件保持不变。</p>
    <p v-if="error" role="alert" class="version-name">{{ error }}</p>
    <p v-if="loading" role="status">正在读取版本记录…</p>
    <p v-else-if="!entries.length && !error">没有可查看的历史版本。</p>
    <ul v-else class="versions">
      <li v-for="item in entries" :key="item.id">
        <div>
          <span>{{ item.modified ? new Date(item.modified * 1000).toLocaleString() : '时间未知' }} · {{ item.deleted ? '删除标记' : formatBytes(item.size) }}</span>
          <small :title="item.id">{{ item.id }}</small>
        </div>
        <span v-if="item.current">当前版本</span>
        <button v-else-if="!item.deleted" class="btn sm" :disabled="!!pending" @click="save(item)">{{ pending === item.id ? '正在另存…' : '另存到本地' }}</button>
      </li>
    </ul>
    <template #actions>
      <button class="btn" :disabled="loading || !!pending" @click="load">刷新</button>
      <button class="btn primary" @click="emit('close')">关闭</button>
    </template>
  </Modal>
</template>

<style scoped>
.version-name { overflow-wrap:anywhere; }
.versions { list-style:none; padding:0; max-height:48vh; overflow:auto; }
.versions li { display:grid; grid-template-columns:minmax(0,1fr) auto; gap:12px; align-items:center; padding:12px 4px; border-bottom:1px solid var(--border-lighter); }
.versions small { display:block; overflow:hidden; text-overflow:ellipsis; color:var(--text-secondary); margin-top:4px; }
</style>
