<script setup>
import { computed } from 'vue'
import { formatSpeed } from '../api'
import { taskErrorText } from '../task-notices'
import UiIcon from './UiIcon.vue'

const props = defineProps({
  task: { type: Object, required: true },
  name: { type: String, required: true },
  icon: { type: String, required: true },
  size: { type: String, default: '' },
  needsReview: Boolean,
  selected: Boolean,
})
const emit = defineEmits(['navigate', 'resume', 'review', 'remove', 'reveal', 'select', 'toggle', 'context'])

const upload = computed(() => props.task.Upload || {})
const localPath = computed(() => props.task.Info?.localFilePath || '')
const inactive = computed(() => !upload.value.IsDowning && (upload.value.IsFailed || upload.value.IsStop))
const status = computed(() => {
  const current = upload.value
  if (current.IsCompleted) return '已完成'
  if (!current.IsDowning && props.needsReview) return '待核对'
  if (current.IsFailed) return '失败'
  if (current.IsStop) return '已停止'
  if (current.stage === 'hashing') return '计算哈希'
  if (current.stage === 'preparing') return '准备目录'
  if (current.stage === 'checking') return '检查秒传'
  if (current.stage === 'resuming') return '检查续传'
  if (current.stage === 'uploading' && current.DownProcess >= 100) return '等待网盘确认'
  return current.IsDowning ? '上传中' : '排队中'
})
const badge = computed(() => ({ 已完成: 'success', 失败: 'error', 已停止: 'warn', 待核对: 'warn' }[status.value] || 'primary'))
const indeterminate = computed(() => ['preparing', 'checking', 'resuming'].includes(upload.value.stage))
const progress = computed(() => {
  if (indeterminate.value) return 0
  const value = upload.value.stage === 'hashing' ? upload.value.stageProgress : upload.value.DownProcess
  return Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : 0
})
const speed = computed(() => upload.value.DownSpeedStr || formatSpeed(upload.value.DownSpeed || 0))
// 停止或失败的原因直接显示在任务行内。
const reason = computed(() => {
  if (!inactive.value || upload.value.IsCompleted) return ''
  if (props.needsReview) return upload.value.issue?.message || '网盘可能已接收文件，请先打开目标目录确认'
  return taskErrorText(upload.value.failedMessage, '上传文件', upload.value.issue)
})

function openTarget() {
  const { user_id, Info } = props.task
  emit('navigate', { userId: user_id, driveId: Info?.drive_id, dirId: upload.value.attempt?.parentId || Info?.parent_file_id, name: '上传目标' })
}
</script>

<template>
  <div class="taskrow" :class="{ selected }" @click="emit('select', $event)" @contextmenu.prevent="emit('context', $event)">
    <div class="rangselect">
      <button class="btn-circle" :class="{ on: selected }" :aria-label="`选择 ${name}`" :aria-pressed="selected" type="button" @click.stop="emit('toggle')">
        <UiIcon :name="selected ? 'check' : 'plus'" :size="13" />
      </button>
    </div>
    <div class="fileicon" :class="'ft-' + icon"><UiIcon :name="icon" :size="20" /></div>
    <div class="filename">
      <div :title="name">{{ name }}</div>
      <div class="fsub" :title="localPath">{{ localPath }}</div>
    </div>
    <div class="filesize">{{ size }}</div>
    <div class="downprogress">
      <div class="transfering-state">
        <p class="text-state"><span :key="status" class="badge content-reveal" :class="badge">{{ status }}</span><span>{{ indeterminate ? '…' : `${progress}%` }}</span></p>
        <div class="progress-total" role="progressbar" :aria-label="`${name}：${status}`" :aria-valuenow="indeterminate ? undefined : progress">
          <div class="progress-current" :class="needsReview ? 'warning' : upload.IsFailed ? 'error' : 'active'" :style="{ '--progress': progress / 100 }"></div>
        </div>
      </div>
    </div>
    <div class="downspeed">{{ speed }}</div>
    <div class="tactions" @click.stop>
      <template v-if="!needsReview && inactive">
        <button class="btn-circle" title="重试上传" @click="emit('resume', task)"><UiIcon name="refresh" :size="14" /></button>
      </template>
      <button v-if="localPath" class="btn-circle" title="打开所在目录" @click="emit('reveal', task)"><UiIcon name="folder" :size="14" /></button>
      <button class="btn-circle danger" :title="needsReview ? '移除任务，不再提醒核对' : '移除任务'" @click="emit('remove', task)"><UiIcon name="x-circle" :size="14" /></button>
    </div>
    <div v-if="reason || needsReview" class="upload-feedback" @click.stop>
      <p v-if="reason" class="text-error">{{ reason }}</p>
      <template v-if="needsReview">
        <button class="btn sm primary" title="打开上传目标目录" @click="openTarget">打开目标目录</button>
        <button class="btn sm" title="确认目标目录中没有此文件后重新上传" @click="emit('review', task)">重新上传</button>
      </template>
    </div>
  </div>
</template>

<style scoped>
.upload-feedback { grid-column: 3 / -1; display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.upload-feedback .text-error { flex: 1 1 220px; min-width: 0; margin: 0; font-size: 12px; line-height: 18px; color: var(--text-secondary); white-space: normal; overflow-wrap: anywhere; user-select: text; }
@media (min-width: 1001px) {
  .taskrow { display: grid; grid-template-columns: var(--upload-columns); row-gap: 8px; }
  .taskrow .downprogress { width: auto; min-width: 0; margin-right: 12px; }
  .taskrow .tactions { justify-content: end; }
}
</style>
