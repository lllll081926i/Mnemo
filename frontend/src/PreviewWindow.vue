<script setup>
import { ref, onMounted, onBeforeUnmount, defineAsyncComponent } from 'vue'
import { EventsOn, WindowHide } from '../wailsjs/runtime/runtime'

const PlayerPanel = defineAsyncComponent(() => import('./components/PlayerPanel.vue'))
const PreviewModal = defineAsyncComponent(() => import('./components/PreviewModal.vue'))

const props = defineProps({ seed: { type: Object, required: true } })
const file = ref(props.seed.file)
const opened = ref(true)
const toast = ref('')
const preview = ref(null)
const backgroundAudio = ref(false)
let stopClose
let closing = false
onMounted(() => { stopClose = EventsOn('preview:close-request', () => {
  if (props.seed.kind === 'video') close()
  else preview.value?.requestClose()
}) })
onBeforeUnmount(() => stopClose?.())
let toastTimer
function notify(message) {
  toast.value = String(message)
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toast.value = '' }, 4000)
}
async function close(force = false) {
  if (closing) return
  if (!force && backgroundAudio.value && props.seed.kind === 'audio') {
    WindowHide()
    return
  }
  closing = true
  WindowHide()
  opened.value = false
  clearTimeout(toastTimer)
  if (window.__mnemoPreviewHasPendingSave?.()) {
    await Promise.race([window.__mnemoPreviewDrain(), new Promise(resolve => setTimeout(resolve, 3000))])
  }
  window.go.app.PreviewHost.Close()
}
</script>

<template>
  <PlayerPanel v-if="opened && seed.kind === 'video'" :account="seed.account" :file="file" :files="seed.files" :capabilities="seed.capabilities" @select-file="file = $event" @close="close" @toast="notify" />
  <PreviewModal v-else-if="opened" ref="preview" :account="seed.account" :file="file" :file-list="seed.files" :capabilities="seed.capabilities" :background-audio="backgroundAudio" @background-audio="backgroundAudio = $event" @stop-close="close(true)" @close="close()" @toast="notify" />
  <Transition name="preview-toast">
    <div
      v-if="toast"
      class="preview-window-toast"
      role="status"
    >{{ toast }}</div>
  </Transition>
</template>

<style>
html.dark.preview-window.media-preview {
  color-scheme: dark;
  --bg-base: #000; --bg-surface: #101010; --bg-elevated: #1b1b1b;
  --bg-hover: #ffffff14; --bg-subtle: #ffffff12;
  --text-primary: #fff; --text-secondary: #d0d0d0; --text-tertiary: #969696;
  --color-primary: #fff; --border-light: #ffffff1a; --border-focus: #fff;
  --listselectbg: #ffffff18; --control-border: #ffffff38;
}
.preview-window body, .preview-window #app { margin: 0; width: 100vw; height: 100vh; overflow: hidden; background: var(--bg-base); }
.preview-window .modal.preview-modal { position: fixed; inset: 0; width: 100vw !important; height: 100vh !important; max-width: none !important; max-height: none !important; border: 0; border-radius: 0; }
.preview-window .preview-modal .modal-head { padding-right: 0; padding-top: 0; }
.preview-window.media-preview .preview-modal svg { color: #fff !important; stroke: #fff; fill: none; stroke-width: 1.6; }
.preview-window .preview-modal .pv-abtn-main { background: #ffffff16; }
.preview-window .preview-modal .modal-head { height: 32px; min-height: 32px; padding: 0 0 0 12px; border-bottom: 1px solid var(--border-light); --wails-draggable: drag; }
.preview-window .preview-modal .modal-window-controls { height: 32px; align-self: stretch; gap: 0; margin: 0; }
.preview-window .preview-modal .modal-window-btn { height: 32px; border: 0; border-radius: 0; }
.preview-window .preview-modal .pv-head-icon { display: none; }
.preview-window .preview-modal .pv-head-title { font-size: 13px; font-weight: 500; }
.preview-window .preview-modal .pv-head-sub { font-size: 10px; }
.preview-window .preview-modal .pv-head-pill { background: var(--bg-subtle); color: var(--text-secondary); }
.preview-window .preview-modal .pv-toolbar { box-shadow: none; background: var(--bg-surface); border-bottom: 1px solid var(--border-light); }
.preview-window.media-preview .preview-modal .btn.primary, .preview-window.media-preview .preview-modal .pv-save-btn { color: #fff; background: #ffffff16; }
.preview-window .preview-modal .pv-audio-cover { box-shadow: none; background: #161616; border: 1px solid #ffffff16; }
.preview-window .preview-modal .pv-audio-title { font-weight: 500; }
.preview-window .preview-modal .pv-image-stage { background: #000; }
.preview-window .preview-modal .pv-ctl-btn.active, .preview-window .preview-modal .pv-abtn.active { background: #ffffff20; }
.preview-window-toast {
  position: fixed; z-index: 9999; bottom: 120px; left: 50%;
  transform: translateX(-50%);
  max-width: min(80vw, 520px); padding: 9px 13px;
  border: 1px solid #ffffff28; border-radius: 10px;
  background: color-mix(in srgb, #202020 88%, transparent); color: #fff;
  box-shadow: 0 12px 32px #0008; font-size: 13px; line-height: 1.5;
  pointer-events: none; text-align: center;
}
.preview-toast-enter-active, .preview-toast-leave-active {
  transition: opacity var(--motion-normal) var(--motion-ease), transform var(--motion-normal) var(--motion-ease);
}
.preview-toast-enter-from, .preview-toast-leave-to {
  opacity: 0;
  transform: translate(-50%, 6px);
}
html.dark.preview-window.oled {
  --bg-surface: #000; --bg-elevated: #000; --bg-subtle: #000; --control-bg: #000;
}
.preview-window.oled .preview-modal .pv-toolbar,
.preview-window.oled .preview-modal .pv-audio-cover,
.preview-window.oled .preview-window-toast { background: #000; }
@media (prefers-reduced-motion: reduce) {
  .preview-toast-enter-active, .preview-toast-leave-active { transition: none; }
}
</style>
