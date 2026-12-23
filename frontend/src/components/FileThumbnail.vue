<script>
import { createThumbnailLoader, thumbnailPrefix } from '../thumbnail-batch'
import { FileThumbnails } from '../../wailsjs/go/app/App'

const loadThumbnail = createThumbnailLoader(FileThumbnails)
</script>

<script setup>
import { computed, ref, watch } from 'vue'
import UiIcon from './UiIcon.vue'

const props = defineProps({ source: String, icon: String, size: Number, failures: Set })
const emit = defineEmits(['failed'])
const loadedSource = ref('')
const localFailed = ref('')
const root = ref(null)
const resolved = ref('')
watch([root, () => props.source], ([node, source], _, onCleanup) => {
  resolved.value = ''
  if (!node || !source?.startsWith(thumbnailPrefix) || props.failures?.has(source) || typeof IntersectionObserver === 'undefined') return
  let active = true
  const observer = new IntersectionObserver(async entries => {
    if (!active || !entries.some(entry => entry.isIntersecting)) return
    observer.disconnect()
    const data = await loadThumbnail(source)
    if (active) resolved.value = data
  })
  observer.observe(node)
  onCleanup(() => { active = false; observer.disconnect() })
}, { flush: 'post' })
watch(() => props.source, (next) => {
  if (localFailed.value && localFailed.value !== next) localFailed.value = ''
})
const candidate = computed(() => {
  const src = props.source
  if (!src || localFailed.value === src || props.failures?.has(src)) return ''
  return src.startsWith(thumbnailPrefix) ? resolved.value : src
})
const ready = computed(() => !!candidate.value && loadedSource.value === candidate.value)

function onLoad(event) {
  if (event.currentTarget.getAttribute('src') === candidate.value) loadedSource.value = candidate.value
}
function onError(event) {
  const failedSource = event.currentTarget.getAttribute('src')
  if (failedSource !== candidate.value) return
  loadedSource.value = ''
  localFailed.value = props.source
  emit('failed', props.source)
}
</script>

<template>
  <span ref="root" class="file-thumbnail" :class="'ft-' + icon" aria-hidden="true">
    <UiIcon class="file-thumbnail-placeholder" :class="{ ready }" :name="icon" :size="size" />
    <img v-if="candidate" :key="candidate" :src="candidate" :class="{ ready }" draggable="false" loading="lazy" decoding="async" alt="" @load="onLoad" @error="onError" />
  </span>
</template>

<style scoped>
.file-thumbnail { width: 100%; height: 100%; display: grid; grid-template: minmax(0, 1fr) / minmax(0, 1fr); place-items: center; }
.file-thumbnail > * { grid-area: 1 / 1; }
.file-thumbnail img { opacity: 0; }
.file-thumbnail img.ready { opacity: 1; }
.file-thumbnail-placeholder.ready { opacity: 0; }
@media (prefers-reduced-motion: no-preference) {
  .file-thumbnail :is(img, .file-thumbnail-placeholder) { transition: opacity var(--motion-fast) var(--motion-ease); }
}
</style>
