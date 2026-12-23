<script setup>
import { computed } from 'vue'
import { formatBytes, formatSpeed, iconOf } from '../api'
import { downTaskStatus, downProgress } from '../download-display'
import UiIcon from './UiIcon.vue'
import TaskIssue from './TaskIssue.vue'

const props = defineProps({
  task: { type: Object, required: true },
  selected: Boolean,
  folderName: { type: String, default: '' },
  relativePath: { type: String, default: '' },
  nested: Boolean,
})
const emit = defineEmits(['select', 'toggle', 'context', 'prioritize', 'pause', 'resume', 'reveal', 'cancel', 'remove', 'open'])

const name = computed(() => props.task.name || props.task.url || props.task.id)
const icon = computed(() => props.task.isDir ? 'folder' : iconOf({ name: props.task.name }))
const running = computed(() => props.task.status === 'downloading')
const canPause = computed(() => running.value || props.task.status === 'queued')
const indeterminate = computed(() => (props.task.isDir && !props.task.scanDone) || (running.value && !!props.task.stage))
const status = computed(() => downTaskStatus(props.task))
const badge = computed(() => ({
  downloading: 'primary',
  queued: 'info',
  completed: 'success',
  failed: 'error',
  canceled: 'warn',
  paused: 'warn',
}[props.task.status] || ''))
const progress = computed(() => downProgress(props.task))
function sizeSummary() {
  if (props.task.isDir && !props.task.scanDone) return '扫描中…'
  const total = Number(props.task.size) || 0
  const done = Number(props.task.downloaded) || 0
  const totalText = formatBytes(props.task.size)
  if (props.task.status === 'downloading' && total > 0 && done > 0 && done < total) {
    return `${formatBytes(done)} / ${totalText}`
  }
  return totalText
}
const subtitle = computed(() => {
  if (props.task.isDir) {
    return `${props.task.scanDone ? '' : '正在扫描目录 · '}${props.task.completedFiles || 0}/${props.task.totalFiles || 0} 个文件${props.task.failedFiles ? ` · 失败 ${props.task.failedFiles}` : ''}`
  }
  return props.relativePath || props.task.localPath || props.task.url || ''
})
</script>

<template>
  <div
    class="taskrow dl-row"
    :class="{ selected, nested, 'is-running': running, 'is-failed': task.status === 'failed' }"
    @click="emit('select', $event)"
    @contextmenu.prevent="emit('context', $event)"
  >
    <div class="rangselect">
      <button
        class="btn-check"
        :class="{ on: selected }"
        :aria-label="`选择 ${name}`"
        :aria-pressed="selected"
        type="button"
        @click.stop="emit('toggle')"
      >
        <UiIcon v-if="selected" name="check" :size="11" />
      </button>
    </div>

    <div class="dl-icon-badge" :class="'ft-' + icon">
      <UiIcon :name="icon" :size="19" />
    </div>

    <div class="dl-main">
      <div class="dl-name-line">
        <span class="dl-name" :title="task.localPath || task.url || name">{{ name }}</span>
        <span v-if="folderName && !nested" class="dl-folder-pill" :title="`来自文件夹：${folderName}`">
          <UiIcon name="folder" :size="11" />
          <span>{{ folderName }}</span>
        </span>
      </div>
      <div class="dl-sub" :title="task.localPath || task.url || ''">{{ subtitle }}</div>
      <TaskIssue v-if="task.status === 'failed'" :issue="task.issue" :reason="task.error" action="下载文件" :user-id="task.user_id" />
      <slot />
    </div>

    <div class="dl-progress-col">
      <div class="dl-progress-meta text-state">
        <span :key="running ? `downloading:${task.stage || ''}` : task.status" class="badge content-reveal" :class="badge">{{ status }}</span>
        <span class="dl-size-text">{{ sizeSummary() }}</span>
        <span class="dl-pct">{{ indeterminate ? '…' : `${progress}%` }}</span>
      </div>
      <div class="dl-bar progress-total" role="progressbar" :aria-label="`${name}：${status}`" :aria-valuenow="indeterminate ? undefined : progress">
        <div
          class="dl-bar-fill progress-current"
          :class="{
            active: canPause,
            succeed: task.status === 'completed',
            error: task.status === 'failed',
            paused: task.status === 'paused' || task.status === 'canceled',
            indeterminate,
          }"
          :style="{ '--progress': indeterminate ? 1 : progress / 100 }"
        ></div>
      </div>
    </div>

    <div class="dl-speed-col">
      <span v-if="running && task.speed > 0" class="dl-speed-val">{{ formatSpeed(task.speed) }}</span>
      <span v-else-if="task.status === 'queued'" class="dl-speed-muted">等待中</span>
      <span v-else class="dl-speed-muted">—</span>
    </div>

    <div class="tactions dl-actions" @click.stop>
      <button v-if="task.status !== 'completed' && !task.isDir && !task.groupId" class="btn-circle" title="优先下载（暂停其他独立任务）" @click="emit('prioritize', task)"><UiIcon name="priority" :size="14" /></button>
      <button v-if="canPause" class="btn-circle" title="暂停" @click="emit('pause', task)"><UiIcon name="pause" :size="14" /></button>
      <button v-else-if="task.status === 'paused' || task.status === 'failed'" class="btn-circle" :title="task.status === 'failed' ? '重试' : '继续'" @click="emit('resume', task)"><UiIcon name="play" :size="14" /></button>
      <button v-if="task.status === 'completed' && task.localPath && !task.isDir" class="btn-circle" title="打开文件" @click="emit('open', task)"><UiIcon name="play" :size="14" /></button>
      <button v-if="task.localPath" class="btn-circle" title="打开所在目录" @click="emit('reveal', task)"><UiIcon name="folder" :size="14" /></button>
      <button v-if="!task.groupId" class="btn-circle danger" title="移除任务" @click="emit('cancel', task)"><UiIcon name="x-circle" :size="14" /></button>
    </div>
  </div>
</template>
