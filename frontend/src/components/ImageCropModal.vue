<script setup>
// 图片/SVG 自定义裁剪弹窗：默认使用整张图片，支持平移、缩放与正方形视口裁剪
import { ref, computed, onBeforeUnmount } from 'vue'
import Modal from './Modal.vue'
import UiIcon from './UiIcon.vue'

const props = defineProps({
  src: { type: String, required: true },
  isSvg: { type: Boolean, default: false },
})
const emit = defineEmits(['confirm', 'cancel'])

const imgEl = ref(null)
const stageEl = ref(null)
const naturalW = ref(0)
const naturalH = ref(0)
const baseScale = ref(1) // 适应视口的基准缩放（使整张图片默认完整包含在裁剪框内）
const userZoom = ref(1)   // 用户缩放倍率 (0.5x - 4x)
const pos = ref({ x: 0, y: 0 })
const isDragging = ref(false)
let dragStart = { x: 0, y: 0, posX: 0, posY: 0 }
let stopDragListeners = null

const CROP_SIZE = 180 // 视口像素大小

const currentScale = computed(() => baseScale.value * userZoom.value)

function resetToFit() {
  userZoom.value = 1
  pos.value = { x: 0, y: 0 }
}

function onImageLoad(e) {
  const img = e.target
  naturalW.value = img.naturalWidth || CROP_SIZE
  naturalH.value = img.naturalHeight || CROP_SIZE
  // 默认将整张图片完整置于 180x180 裁剪视口内
  const maxDim = Math.max(naturalW.value, naturalH.value)
  baseScale.value = maxDim > 0 ? CROP_SIZE / maxDim : 1
  resetToFit()
}

function clampPos(x, y) {
  const halfW = (naturalW.value * currentScale.value) / 2
  const halfH = (naturalH.value * currentScale.value) / 2
  const limitX = Math.max(CROP_SIZE / 2, halfW + CROP_SIZE / 2 - 24)
  const limitY = Math.max(CROP_SIZE / 2, halfH + CROP_SIZE / 2 - 24)
  return {
    x: Math.max(-limitX, Math.min(limitX, x)),
    y: Math.max(-limitY, Math.min(limitY, y)),
  }
}

function onWheel(e) {
  e.preventDefault()
  const factor = e.deltaY < 0 ? 1.12 : 1 / 1.12
  const nextZoom = Math.min(4, Math.max(0.4, Number((userZoom.value * factor).toFixed(3))))
  userZoom.value = nextZoom
  pos.value = clampPos(pos.value.x, pos.value.y)
}

function onPointerDown(e) {
  if (e.button !== 0) return
  stopDragListeners?.()
  isDragging.value = true
  dragStart = { x: e.clientX, y: e.clientY, posX: pos.value.x, posY: pos.value.y }
  const onMove = (ev) => {
    if (!isDragging.value) return
    pos.value = clampPos(
      dragStart.posX + (ev.clientX - dragStart.x),
      dragStart.posY + (ev.clientY - dragStart.y),
    )
  }
  const onUp = () => {
    isDragging.value = false
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    window.removeEventListener('pointercancel', onUp)
    window.removeEventListener('blur', onUp)
    if (stopDragListeners === onUp) stopDragListeners = null
  }
  stopDragListeners = onUp
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
  window.addEventListener('pointercancel', onUp)
  window.addEventListener('blur', onUp)
}

onBeforeUnmount(() => {
  stopDragListeners?.()
})

function cropAndConfirm() {
  // 如果是 SVG 且未做任何平移缩放，直接返回原矢量 Data URL 保留无限精度
  if (props.isSvg && userZoom.value === 1 && pos.value.x === 0 && pos.value.y === 0) {
    emit('confirm', props.src)
    return
  }

  const canvas = document.createElement('canvas')
  const OUT_SIZE = 128
  canvas.width = OUT_SIZE
  canvas.height = OUT_SIZE
  const ctx = canvas.getContext('2d')
  if (!ctx || !imgEl.value) {
    emit('confirm', props.src)
    return
  }

  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'

  // 将裁剪视口内的变换映射到 128x128 Canvas
  const outRatio = OUT_SIZE / CROP_SIZE
  ctx.save()
  ctx.translate(OUT_SIZE / 2 + pos.value.x * outRatio, OUT_SIZE / 2 + pos.value.y * outRatio)
  const drawW = naturalW.value * currentScale.value * outRatio
  const drawH = naturalH.value * currentScale.value * outRatio
  ctx.drawImage(imgEl.value, -drawW / 2, -drawH / 2, drawW, drawH)
  ctx.restore()

  const croppedDataUrl = canvas.toDataURL('image/png')
  emit('confirm', croppedDataUrl)
}
</script>

<template>
  <Modal title="调整与裁剪图标" width="360px" @close="emit('cancel')">
    <div class="crop-container">
      <div
        ref="stageEl"
        class="crop-stage"
        :class="{ grabbing: isDragging }"
        @wheel="onWheel"
        @pointerdown="onPointerDown"
      >
        <!-- 原始图片变换层 -->
        <div
          class="crop-img-layer"
          :style="{
            transform: `translate(${pos.x}px, ${pos.y}px) scale(${currentScale})`,
            width: naturalW ? naturalW + 'px' : 'auto',
            height: naturalH ? naturalH + 'px' : 'auto',
          }"
        >
          <img
            ref="imgEl"
            :src="src"
            alt="待裁剪图片"
            draggable="false"
            @load="onImageLoad"
          />
        </div>

        <!-- 裁剪遮罩层：高亮居中 180x180 裁剪视口 -->
        <div class="crop-mask">
          <div class="crop-hole"></div>
        </div>
      </div>

      <!-- 调节控制条 -->
      <div class="crop-controls">
        <button class="btn sm" type="button" title="缩小" aria-label="缩小" :disabled="userZoom <= 0.4" @click="userZoom = Math.max(0.4, Number((userZoom / 1.2).toFixed(2)))">−</button>
        <input
          type="range"
          min="0.4"
          max="4"
          step="0.05"
          v-model.number="userZoom"
          class="crop-slider"
          aria-label="缩放比例"
        />
        <button class="btn sm" type="button" title="放大" aria-label="放大" :disabled="userZoom >= 4" @click="userZoom = Math.min(4, Number((userZoom * 1.2).toFixed(2)))">＋</button>
        <button class="btn sm" type="button" title="还原为适应全图" @click="resetToFit">适应全图</button>
      </div>
    </div>

    <template #actions>
      <button class="btn" type="button" @click="emit('cancel')">取消</button>
      <button class="btn primary" type="button" @click="cropAndConfirm">
        <UiIcon name="check" :size="13" />
        <span>应用图标</span>
      </button>
    </template>
  </Modal>
</template>

<style scoped>
.crop-container {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
}
.crop-stage {
  position: relative;
  width: 240px;
  height: 240px;
  background-color: var(--bg-subtle);
  background-image:
    linear-gradient(45deg, color-mix(in srgb, var(--border-light) 45%, transparent) 25%, transparent 25%),
    linear-gradient(-45deg, color-mix(in srgb, var(--border-light) 45%, transparent) 25%, transparent 25%),
    linear-gradient(45deg, transparent 75%, color-mix(in srgb, var(--border-light) 45%, transparent) 75%),
    linear-gradient(-45deg, transparent 75%, color-mix(in srgb, var(--border-light) 45%, transparent) 75%);
  background-size: 16px 16px;
  background-position: 0 0, 0 8px, 8px -8px, -8px 0;
  border-radius: var(--radius-md);
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  user-select: none;
  touch-action: none;
  cursor: grab;
  border: 1px solid var(--border-light);
}
.crop-stage.grabbing { cursor: grabbing; }
.crop-img-layer {
  position: absolute;
  display: flex;
  align-items: center;
  justify-content: center;
  transform-origin: center center;
  pointer-events: none;
}
.crop-img-layer img {
  display: block;
  max-width: none;
  max-height: none;
  object-fit: contain;
}
.crop-mask {
  position: absolute;
  inset: 0;
  pointer-events: none;
  display: flex;
  align-items: center;
  justify-content: center;
}
/* 裁剪视口高亮盒：使用有限阴影替代 9999px 大纹理 */
.crop-hole {
  width: 180px;
  height: 180px;
  border-radius: 12px;
  box-shadow: 0 0 0 120px rgba(0, 0, 0, 0.45), inset 0 0 0 1.5px rgba(255, 255, 255, 0.9);
}
.crop-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 0 4px;
}
.crop-slider {
  flex: 1;
  height: 4px;
  accent-color: var(--color-primary);
  cursor: pointer;
}
</style>
