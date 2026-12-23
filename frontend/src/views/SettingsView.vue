<script setup>
// 设置页：简短分组导航 + 右侧紧凑设置卡片
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
const appVersion = typeof __APP_VERSION__ !== 'undefined' ? __APP_VERSION__ : '0.4.12'
import { GetSettings, SaveSettings, GetDownloadDirectory, OpenDownloadDirectory, ClearCache, PickDirectory, RevealInFolder, GetLogPath, ClearLogs, ExportLogs } from '../api'
import { Environment } from '../../wailsjs/runtime/runtime'
import { getPrefs, setPref } from '../appearance'
import { DOWNLOAD_SOUNDS, createDownloadSoundPlayer } from '../download-sounds'
import SegTabs from '../components/SegTabs.vue'
import UiIcon from '../components/UiIcon.vue'
import UiSelect from '../components/UiSelect.vue'
import { shortcuts, formatShortcut } from '../shortcuts'

const shortcutScopes = [
  { id: 'global', label: '全局' },
  { id: 'pan', label: '网盘页' },
].map((scope) => ({ ...scope, items: shortcuts.filter((shortcut) => shortcut.scope === scope.id) }))
import ConfirmModal from '../components/ConfirmModal.vue'
import DiagnosticsPanel from '../components/DiagnosticsPanel.vue'
import { cleanBackupPrefs } from '../workspace'
import { ListFavorites, RestoreFavorite, listAccounts, setAccountCustomMeta as saveAccountMeta, exportPreferences, importPreferences } from '../api'

const emit = defineEmits(['toast', 'theme', 'update', 'clear-cache'])
const backupBusy = ref(false), pendingBackup = ref(null)
async function exportPrefs() {
  if (backupBusy.value) return
  backupBusy.value = true
  try {
    const preferences = cleanBackupPrefs(getPrefs())
    for (const account of await listAccounts()) {
      if (account.custom_name) preferences.accountAliases[account.user_id] = account.custom_name
      if (account.custom_icon) preferences.accountIcons[account.user_id] = account.custom_icon
    }
    const payload = { format: 'mnemo-preferences', version: 1, preferences: cleanBackupPrefs(preferences), theme: settings.value.theme, favorites: await ListFavorites('', '') }
    const path = await exportPreferences(JSON.stringify(payload, null, 2))
    if (path) emit('toast', '偏好已导出', 'success')
  } catch(e) { emit('toast', String(e), 'error') }
  finally { backupBusy.value = false }
}
async function readBackup() {
  if (backupBusy.value) return
  backupBusy.value = true
  try {
    const raw = await importPreferences()
    if (!raw) return
    const data = JSON.parse(raw)
    if (data.format !== 'mnemo-preferences' || data.version !== 1 || !data.preferences || typeof data.preferences !== 'object') throw new Error('不支持的备份格式')
    const favorites = Array.isArray(data.favorites) ? data.favorites : []
    if (favorites.length > 10000 || favorites.some(f => !f || ['user_id','drive_id','file_id','name'].some(k => typeof f[k] !== 'string'))) throw new Error('收藏数据无效')
    pendingBackup.value = { preferences: cleanBackupPrefs(data.preferences), theme: ['light','dark','system'].includes(data.theme) ? data.theme : 'system', favorites }
  } catch(e) { emit('toast', String(e), 'error') }
  finally { backupBusy.value = false }
}
async function restorePrefs() {
  const data = pendingBackup.value
  if (!data || backupBusy.value) return
  backupBusy.value = true
  try {
    const accounts = await listAccounts()
    for (const acc of accounts) {
      const aliases = data.preferences.accountAliases || {}, icons = data.preferences.accountIcons || {}
      if (Object.hasOwn(aliases, acc.user_id) || Object.hasOwn(icons, acc.user_id)) await saveAccountMeta(acc.user_id, aliases[acc.user_id] ?? acc.custom_name ?? '', icons[acc.user_id] ?? acc.custom_icon ?? '')
    }
    for (const favorite of data.favorites) await RestoreFavorite(favorite)
    for (const [key, value] of Object.entries(data.preferences)) setPref(key, value)
    const current = await GetSettings()
    await SaveSettings({ ...current, theme: data.theme })
    prefs.value = getPrefs(); settings.value.theme = data.theme; emit('theme', data.theme)
    pendingBackup.value = null
    emit('toast', '偏好设置已恢复', 'success')
  } catch(e) { emit('toast', '恢复失败：' + String(e), 'error') }
  finally { backupBusy.value = false }
}

const defaults = {
  theme: 'system',
  defaultTab: 'pan',
  proxy: '',
  downloadDir: '',
  maxConcurrentDownloads: 3,
  maxDownloadConnections: 8,
  verifyDownloadHash: false,
  maxDownloadSpeed: 0,
  maxUploadSpeed: 0,
  autoUpdate: true,
  confirmUpdate: true,
  playbackResume: true,
  keepTasks: true,
  closeToTray: true,
  logLevel: 'info',
}

const settings = ref({ ...defaults })
const loaded = ref(false)
const saveError = ref('')
let lastSavedSettings = null
const loadError = ref('')
const loadingSettings = ref(false)
const saving = ref(false)
const clearingCache = ref(false)
const clearingLogs = ref(false)
const exportingLogs = ref(false)
const logPath = ref('')
const effectiveDownloadDir = ref(''), downloadDirError = ref('')
const downloadDirSaveError = ref('')
const pickingDownloadDir = ref(false)
let directoryReadSeq = 0
let directoryPickSeq = 0
let settingsLoadSeq = 0
let savedDownloadDir = ''
let requestedDownloadDir = ''
async function refreshDownloadDirectory(directory) {
  const seq = ++directoryReadSeq
  try {
    const dir = await GetDownloadDirectory()
    if (seq !== directoryReadSeq) return
    effectiveDownloadDir.value = dir || ''
    downloadDirError.value = ''
    if (directory && dir && savedDownloadDir === directory) {
      savedDownloadDir = dir
      if (requestedDownloadDir === directory) requestedDownloadDir = dir
      if (settings.value.downloadDir === directory) settings.value.downloadDir = dir
    }
  } catch (error) {
    if (seq !== directoryReadSeq) return
    effectiveDownloadDir.value = ''
    downloadDirError.value = String(error?.message || error)
  }
}
let pendingSave = false
const bodyEl = ref(null)
const activeNav = ref('general')

const groups = [
  { id: 'general', label: '外观与基础', detail: '主题与启动', icon: 'settings' },
  { id: 'pan', label: '文件与浏览', detail: '视图与排序', icon: 'cloud' },
  { id: 'transfer', label: '传输与连接', detail: '路径、限速、代理', icon: 'download' },
  { id: 'player', label: '媒体播放', detail: '续播与字幕', icon: 'play' },
  { id: 'maintenance', label: '数据与维护', detail: '缓存与日志', icon: 'database' },
  { id: 'update', label: '关于与更新', detail: '版本与更新', icon: 'refresh' },
]
const activeNavIndex = computed(() => Math.max(0, groups.findIndex(group => group.id === activeNav.value)))

// 纯前端偏好
const prefs = ref(getPrefs())
const draftVolume = ref(null)
const shownVolume = computed(() => draftVolume.value ?? prefs.value.defaultVolume)
const testSoundPlayer = createDownloadSoundPlayer()
function onPref(key, value) {
  if (key === 'downloadSoundType' || (key === 'downloadSound' && !value)) testSoundPlayer.stop()
  prefs.value = { ...prefs.value, [key]: value }
  setPref(key, value)
}

function commitVolume() {
  if (draftVolume.value === null) return
  const volume = draftVolume.value
  draftVolume.value = null
  if (volume !== prefs.value.defaultVolume) onPref('defaultVolume', volume)
}

async function playTestSound() {
  if (await testSoundPlayer.play(prefs.value.downloadSoundType)) emit('toast', '正在试听提示音', 'success')
}

const speedOptions = [
  { value: 0.5, label: '0.5x' },
  { value: 0.75, label: '0.75x' },
  { value: 1, label: '1.0x' },
  { value: 1.25, label: '1.25x' },
  { value: 1.5, label: '1.5x' },
  { value: 2, label: '2.0x' },
]

const seekStepOptions = [
  { value: 5, label: '5 秒' },
  { value: 10, label: '10 秒' },
  { value: 15, label: '15 秒' },
  { value: 30, label: '30 秒' },
]

const tabOptions = [
  { key: 'pan', label: '网盘' },
  { key: 'transfer', label: '传输' },
  { key: 'sync', label: '同步' },
  { key: 'share', label: '分享' },
]

const sortKeyOptions = [
  { value: 'name', label: '名称' },
  { value: 'time', label: '修改时间' },
  { value: 'size', label: '大小' },
]

async function loadSettings() {
  if (loadingSettings.value) return
  const seq = ++settingsLoadSeq
  loadingSettings.value = true
  loaded.value = false
  loadError.value = ''
  try {
    const s = (await GetSettings()) || {}
    if (seq !== settingsLoadSeq) return
    settings.value = {
      ...defaults,
      ...s,
      // Backend stores bytes/s; the settings UI presents the friendlier KB/s.
      maxDownloadSpeed: (Number(s.maxDownloadSpeed) || 0) / 1024,
      maxUploadSpeed: (Number(s.maxUploadSpeed) || 0) / 1024,
    }

    savedDownloadDir = requestedDownloadDir = settings.value.downloadDir || ''
    settings.value.logLevel = settings.value.logLevel || 'info'
    lastSavedSettings = { ...settings.value }
    logPath.value = ''
    loaded.value = true
    void Promise.resolve().then(() => GetLogPath()).then(path => {
      if (seq === settingsLoadSeq) logPath.value = path || ''
    }).catch(() => {})
    void refreshDownloadDirectory()
  } catch (e) {
    if (seq === settingsLoadSeq) loadError.value = '设置加载失败：' + String(e?.message || e)
  } finally {
    if (seq === settingsLoadSeq) loadingSettings.value = false
  }
}
onMounted(() => {
  loadSettings()
  bodyEl.value?.addEventListener('scroll', onScroll, { passive: true })
})

onBeforeUnmount(() => {
  commitVolume()
  testSoundPlayer.stop()
  ++settingsLoadSeq
  ++directoryReadSeq
  ++directoryPickSeq
  bodyEl.value?.removeEventListener('scroll', onScroll)
  if (scrollFrame) cancelAnimationFrame(scrollFrame)
})

function scrollTo(id) {
  const root = bodyEl.value
  const section = root?.querySelector('#sg-' + id)
  if (!root || !section || !loaded.value) return
  const top = Math.max(0, Math.min(sectionTop(section) - 20, root.scrollHeight - root.clientHeight))
  const behavior = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth'
  if (scrollFrame) cancelAnimationFrame(scrollFrame)
  scrollFrame = 0
  activeNav.value = id
  navScrollTop = Math.abs(top - root.scrollTop) > 1 ? top : null
  root.scrollTo({ top, behavior: navScrollTop === null ? 'instant' : behavior })
}

const sectionTop = section => section.offsetTop + section.parentElement.offsetTop

let scrollFrame = 0
let navScrollTop = null
function interruptNavScroll() {
  if (navScrollTop === null) return
  navScrollTop = null
  const root = bodyEl.value
  root?.scrollTo({ top: root.scrollTop, behavior: 'instant' })
  onScroll()
}

function onScroll() {
  const root = bodyEl.value
  if (navScrollTop !== null && root) {
    const destination = Math.min(navScrollTop, root.scrollHeight - root.clientHeight)
    if (Math.abs(destination - root.scrollTop) <= 1) navScrollTop = null
    return
  }
  if (scrollFrame) return
  scrollFrame = requestAnimationFrame(() => {
    scrollFrame = 0
    updateActiveSection()
  })
}
function updateActiveSection() {
  const root = bodyEl.value
  if (!root || navScrollTop !== null || !loaded.value) return
  const bottom = root.scrollHeight - root.clientHeight
  if (bottom > 1 && root.scrollTop >= bottom - 1) {
    activeNav.value = groups.at(-1).id
    return
  }
  let current = groups[0].id
  for (const g of groups) {
    const el = root.querySelector('#sg-' + g.id)
    if (el && sectionTop(el) <= root.scrollTop + 96) current = g.id
  }
  activeNav.value = current
}

async function save(silent) {
  if (!loaded.value) return
  if (saving.value) { pendingSave = true; return }
  saving.value = true
  const directory = requestedDownloadDir
  const directoryChanged = directory !== savedDownloadDir
  try {
    const submitted = { ...settings.value, downloadDir: directory }
    const s = { ...submitted }
    s.maxConcurrentDownloads = Math.min(8, Math.max(1, Math.trunc(Number(s.maxConcurrentDownloads) || 1)))
    settings.value.maxConcurrentDownloads = s.maxConcurrentDownloads
    s.maxDownloadConnections = Math.min(16, Math.max(1, Math.trunc(Number(s.maxDownloadConnections) || 8)))
    settings.value.maxDownloadConnections = s.maxDownloadConnections
    s.maxDownloadSpeed = Math.round(Math.max(0, Number(s.maxDownloadSpeed) || 0) * 1024)
    s.maxUploadSpeed = Math.round(Math.max(0, Number(s.maxUploadSpeed) || 0) * 1024)
    await SaveSettings(s)
    lastSavedSettings = { ...submitted, maxDownloadConnections: s.maxDownloadConnections, maxConcurrentDownloads: s.maxConcurrentDownloads }
    if (!pendingSave) saveError.value = ''
    savedDownloadDir = directory
    if (directoryChanged || downloadDirError.value) void refreshDownloadDirectory(directory.trim() ? directory : undefined)
    if (!silent) emit('toast', '设置已保存', 'success')
    return true
  } catch (e) {
    if (directoryChanged && requestedDownloadDir === directory) {
      requestedDownloadDir = savedDownloadDir
      const activeDirectory = effectiveDownloadDir.value || savedDownloadDir || '系统默认下载目录'
      downloadDirSaveError.value = `保存下载目录失败：${String(e?.message || e)}。仍使用：${activeDirectory}`
    }
    if (!pendingSave) {
      const changed = Object.keys(settings.value).some(key => key !== 'downloadDir' && settings.value[key] !== lastSavedSettings?.[key])
      saveError.value = changed ? `设置未保存：${String(e?.message || e)}` : ''
    }
    return false
  } finally {
    saving.value = false
    if (pendingSave) { pendingSave = false; save(true) }
  }
}

function toggle(key) {
  settings.value[key] = !settings.value[key]
  save(true)
}

function onThemeChange(theme) {
  settings.value.theme = theme
  emit('theme', theme)
  save(true)
}

function onInputCommit() {
  save(true)
}

function commitDownloadDir(event) {
  if (event?.isComposing || event?.keyCode === 229 || settings.value.downloadDir === requestedDownloadDir) return
  downloadDirSaveError.value = ''
  requestedDownloadDir = settings.value.downloadDir
  return save(true)
}

async function pickDownloadDir() {
  if (pickingDownloadDir.value) return
  pickingDownloadDir.value = true
  const seq = ++directoryPickSeq
  const previous = settings.value.downloadDir
  let dir
  try { dir = await PickDirectory('选择下载文件夹', effectiveDownloadDir.value || '') }
  catch (error) {
    if (seq === directoryPickSeq) emit('toast', '选择下载目录失败：' + String(error?.message || error), 'error')
    return
  } finally {
    if (seq === directoryPickSeq) pickingDownloadDir.value = false
  }
  if (!dir || seq !== directoryPickSeq || settings.value.downloadDir !== previous) return
  settings.value.downloadDir = dir
  commitDownloadDir()
}

async function openDownloadDir() {
  try { await OpenDownloadDirectory() }
  catch (error) { emit('toast', '打开下载目录失败：' + String(error?.message || error), 'error') }
}

async function resetDownloadDir() {
  if (saving.value || !requestedDownloadDir) {
    if (!saving.value) {
      settings.value.downloadDir = ''
      downloadDirSaveError.value = ''
    }
    return
  }
  const previous = requestedDownloadDir
  settings.value.downloadDir = ''
  if (!(await commitDownloadDir()) && !settings.value.downloadDir) settings.value.downloadDir = previous
}

function setDownloadLimitPreset(kb) {
  settings.value.maxDownloadSpeed = kb
  save(true)
}
function setUploadLimitPreset(kb) {
  settings.value.maxUploadSpeed = kb
  save(true)
}

async function clearCache() {
  if (clearingCache.value) return
  clearingCache.value = true
  try {
    await ClearCache()
    emit('clear-cache')
    emit('toast', '缓存已清除', 'success')
  } catch (e) {
    emit('toast', '清除缓存失败: ' + String(e), 'error')
  } finally {
    clearingCache.value = false
  }
}

async function clearLogs() {
  if (clearingLogs.value) return
  clearingLogs.value = true
  try {
    await ClearLogs()
    logPath.value = await GetLogPath()
    emit('toast', '日志已清除', 'success')
  } catch (e) {
    emit('toast', '清除日志失败: ' + String(e), 'error')
  } finally {
    clearingLogs.value = false
  }
}

async function exportLogs() {
  if (exportingLogs.value) return
  exportingLogs.value = true
  try {
    const path = await ExportLogs()
    if (path) emit('toast', '日志已导出', 'success')
  } catch (e) {
    emit('toast', '导出日志失败: ' + String(e), 'error')
  } finally {
    exportingLogs.value = false
  }
}
</script>

<template>
  <div class="settings-layout settings-view">
    <ConfirmModal v-if="pendingBackup" title="恢复偏好设置" message="此操作将应用备份中的偏好设置并合并收藏。登录账号不受影响。确定恢复？" @cancel="pendingBackup = null" @ok="restorePrefs" />
    <aside class="settings-nav" aria-label="设置分类">
      <div class="sn-active-pill" aria-hidden="true" :style="{ transform: `translateY(${activeNavIndex * 54}px)` }" />
      <button
        v-for="g in groups"
        :key="g.id"
        type="button"
        class="sn-item"
        :class="{ active: activeNav === g.id }"
        :aria-current="activeNav === g.id ? 'location' : undefined"
        @click="scrollTo(g.id)"
      >
        <UiIcon :name="g.icon" :size="16" />
        <span class="sn-copy"><b>{{ g.label }}</b><small>{{ g.detail }}</small></span>
      </button>
    </aside>

    <div class="settings-body" ref="bodyEl" @wheel.passive="interruptNavScroll" @pointerdown="interruptNavScroll" @keydown="interruptNavScroll">
      <div v-if="loadError" role="alert" class="sg-row">
        <span>{{ loadError }}</span>
        <button class="btn" @click="loadSettings">重试</button>
      </div>
      <div v-if="saveError" role="alert" class="settings-save-error">
        <span>{{ saveError }}</span>
        <button class="btn sm" :disabled="saving" @click="save(false)">重试保存</button>
      </div>
      <div v-if="loadingSettings" role="status">正在加载设置…</div>
      <div v-show="loaded" class="settings-column content-reveal">
        <header class="settings-intro">
          <p>设置</p>
        </header>
        <!-- 1. 基础 -->
        <section class="settings-group" id="sg-general">
          <header class="sg-heading"><div><h2>外观与基础</h2></div></header>
          <div class="sg-card">
            <div class="sg-row"><div class="sg-text"><span class="sg-label">偏好备份</span><span class="sg-desc">备份外观、自定义名称、排序与收藏，不包含登录凭据</span></div><div class="sg-control"><button class="btn" :disabled="backupBusy" @click="exportPrefs">导出</button><button class="btn" :disabled="backupBusy" @click="readBackup">恢复</button></div></div>
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">界面风格</span><span class="sg-desc">两种风格均支持浅色与深色</span></div>
              <div class="sg-control theme-style-options">
                <button v-for="style in [{ value: 'paper', label: '静谧纸感' }, { value: 'mono', label: '极简黑白' }]" :key="style.value" type="button" class="theme-style-card" :data-style="style.value" :class="{ active: prefs.themeStyle === style.value }" :aria-pressed="prefs.themeStyle === style.value" @click="onPref('themeStyle', style.value)"><span class="theme-style-swatch" :data-preview="style.value" aria-hidden="true"><i></i><i></i><i></i></span><span>{{ style.label }}</span><UiIcon v-if="prefs.themeStyle === style.value" name="check" :size="14" /></button>
              </div>
            </div>
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">明暗模式</span></div>
              <div class="sg-control">
                <div class="theme-cards">
                  <button
                    class="theme-card"
                    :class="{ active: settings.theme === 'system' || !settings.theme }"
                    @click="onThemeChange('system')"
                  >
                    <UiIcon name="monitor" :size="14" /><span>跟随系统</span>
                  </button>
                  <button
                    class="theme-card"
                    :class="{ active: settings.theme === 'light' }"
                    @click="onThemeChange('light')"
                  >
                    <UiIcon name="sun" :size="14" /><span>浅色</span>
                  </button>
                  <button
                    class="theme-card"
                    :class="{ active: settings.theme === 'dark' }"
                    @click="onThemeChange('dark')"
                  >
                    <UiIcon name="moon" :size="14" /><span>深色</span>
                  </button>
                </div>
              </div>
            </div>

            <div class="sg-row oled-background-row">
              <div class="sg-text">
                <span class="sg-label" id="oled-background-label">OLED 纯黑背景</span>
                <span class="sg-desc">深色模式下使用纯黑背景（省电且对比度更高）</span>
              </div>
              <div class="sg-control oled-background-control">
                <button type="button" class="switch" role="switch" aria-labelledby="oled-background-label"
                  :aria-checked="prefs.oledBackground" :class="{ on: prefs.oledBackground }"
                  @click="onPref('oledBackground', !prefs.oledBackground)"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">默认启动页面</span></div>
              <div class="sg-control">
                <SegTabs
                  aria-label="默认启动页面"
                  :options="tabOptions"
                  :modelValue="settings.defaultTab || 'pan'"
                  @update:modelValue="(v) => { settings.defaultTab = v; save(true) }"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">关闭窗口时隐藏到托盘</span>
                <span class="sg-desc">可从托盘菜单退出应用。系统托盘不可用时，关闭窗口将退出应用。</span>
              </div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="关闭窗口时隐藏到托盘" :aria-checked="settings.closeToTray !== false" :class="{ on: settings.closeToTray !== false }" @click="toggle('closeToTray')"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">下载完成提示音</span></div>
              <div class="sg-control">
                <UiSelect
                  :model-value="prefs.downloadSoundType"
                  :options="DOWNLOAD_SOUNDS"
                  placeholder="选择提示音"
                  @update:modelValue="(value) => onPref('downloadSoundType', value)"
                />
                <button v-if="prefs.downloadSound" class="tbtn xs" @click="playTestSound">
                  <UiIcon name="play" :size="12" />试听
                </button>
                <button type="button" class="switch" role="switch" aria-label="下载完成提示音" :aria-checked="prefs.downloadSound" :class="{ on: prefs.downloadSound }" @click="onPref('downloadSound', !prefs.downloadSound)"></button>
              </div>
            </div>
          </div>
        </section>

        <!-- 2. 文件 -->
        <section class="settings-group" id="sg-pan">
          <header class="sg-heading"><div><h2>文件与浏览</h2></div></header>
          <div class="sg-card">
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">默认视图</span></div>
              <div class="sg-control">
                <SegTabs
                  aria-label="默认视图"
                  :options="[{ key: 'list', label: '列表' }, { key: 'grid', label: '网格' }, { key: 'columns', label: '分栏' }]"
                  :modelValue="prefs.viewMode"
                  @update:modelValue="(v) => onPref('viewMode', v)"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">默认排序</span></div>
              <div class="sg-control">
                <UiSelect
                  aria-label="默认排序"
                  :modelValue="prefs.defaultSortKey || 'name'"
                  :options="sortKeyOptions"
                  style="width:116px"
                  @update:modelValue="(v) => onPref('defaultSortKey', v)"
                />
                <SegTabs
                  aria-label="排序方向"
                  :options="[{ key: 'asc', label: '升序' }, { key: 'desc', label: '降序' }]"
                  :modelValue="prefs.defaultSortAsc ? 'asc' : 'desc'"
                  @update:modelValue="(v) => onPref('defaultSortAsc', v === 'asc')"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">目录树悬停预览</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="目录树悬停预览" :aria-checked="prefs.hoverPreview" :class="{ on: prefs.hoverPreview }" @click="onPref('hoverPreview', !prefs.hoverPreview)"></button>
              </div>
            </div>
          </div>

          <details class="sg-card sg-shortcuts">
            <summary class="sg-row sg-shortcuts-summary">
              <div class="sg-text"><span class="sg-label">键盘快捷键</span><span class="sg-desc">{{ shortcuts.length }} 个应用级快捷键</span></div>
              <UiIcon name="chevron-right" :size="14" />
            </summary>
            <div class="sg-shortcut-grid" role="table" aria-label="键盘快捷键">
              <template v-for="scope in shortcutScopes" :key="scope.id">
                <div class="sg-shortcut-scope" role="row"><span role="columnheader">{{ scope.label }}</span></div>
                <div v-for="shortcut in scope.items" :key="shortcut.id" class="sg-shortcut-item" role="row">
                  <span class="sg-shortcut-label" role="cell">{{ shortcut.label }}</span>
                  <kbd class="sg-shortcut-keys" role="cell">{{ formatShortcut(shortcut.keys) }}<template v-if="shortcut.alias"> / {{ formatShortcut({ ...shortcut.keys, code: shortcut.alias[0] }) }}</template></kbd>
                </div>
              </template>
            </div>
          </details>
        </section>

        <!-- 3. 传输 -->
        <section class="settings-group" id="sg-transfer">
          <header class="sg-heading"><div><h2>传输与连接</h2></div></header>
          <div class="sg-card">
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">下载保存目录</span><span class="sg-desc">留空默认保存至系统「下载」目录</span></div>
              <div class="sg-control sg-control-grow">
                <input
                  class="input"
                  v-model="settings.downloadDir"
                  aria-label="下载保存目录"
                  :placeholder="effectiveDownloadDir || '系统默认下载目录'"
                  :title="downloadDirSaveError || downloadDirError || effectiveDownloadDir"
                  :aria-describedby="downloadDirSaveError || downloadDirError ? 'settings-download-dir-error' : undefined"
                  @blur="commitDownloadDir"
                  @keydown.enter="commitDownloadDir"
                />
                <button class="btn sm" :aria-busy="pickingDownloadDir" :aria-disabled="pickingDownloadDir" @click="pickDownloadDir">{{ pickingDownloadDir ? '选择中…' : '选择' }}</button>
                <button class="btn sm" :disabled="!effectiveDownloadDir || saving" @click="openDownloadDir">打开</button>
                <button v-if="settings.downloadDir" class="btn sm" :disabled="saving" @click="resetDownloadDir">恢复默认</button>
              </div>
            </div>
            <div v-if="downloadDirSaveError || downloadDirError" id="settings-download-dir-error" class="sg-row" role="alert"><span class="sg-desc">{{ downloadDirSaveError || downloadDirError }}</span></div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">最大并发下载数</span><span class="sg-desc">同时下载的文件数量，与单文件连接数独立</span></div>
              <div class="sg-control">
                <input
                  class="input input-sm"
                  type="number"
                  min="1"
                  max="8"
                  v-model.number="settings.maxConcurrentDownloads"
                  aria-label="最大并发下载数"
                  @blur="onInputCommit"
                  @keydown.enter="onInputCommit"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">下载限速</span>
                <span class="sg-desc">单位 KB/s，0 为不限速</span>
              </div>
              <div class="sg-control">
                <input
                  class="input input-sm"
                  type="number"
                  min="0"
                  v-model.number="settings.maxDownloadSpeed"
                  aria-label="下载限速（KB/s，0 为不限速）"
                  placeholder="0"
                  @blur="onInputCommit"
                  @keydown.enter="onInputCommit"
                />
                <div class="preset-pills">
                  <button class="pill-btn" :class="{ active: !settings.maxDownloadSpeed }" @click="setDownloadLimitPreset(0)">不限速</button>
                  <button class="pill-btn" :class="{ active: settings.maxDownloadSpeed === 5120 }" @click="setDownloadLimitPreset(5120)">5M</button>
                  <button class="pill-btn" :class="{ active: settings.maxDownloadSpeed === 10240 }" @click="setDownloadLimitPreset(10240)">10M</button>
                  <button class="pill-btn" :class="{ active: settings.maxDownloadSpeed === 20480 }" @click="setDownloadLimitPreset(20480)">20M</button>
                </div>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">下载内容校验</span>
                <span class="sg-desc">下载完成后校验完整性，若网盘无哈希则仅校验文件大小</span>
              </div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="下载内容校验" :aria-checked="settings.verifyDownloadHash" :class="{ on: settings.verifyDownloadHash }" @click="toggle('verifyDownloadHash')"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">上传限速</span>
                <span class="sg-desc">单位 KB/s，0 为不限速</span>
              </div>
              <div class="sg-control">
                <input
                  class="input input-sm"
                  type="number"
                  min="0"
                  v-model.number="settings.maxUploadSpeed"
                  aria-label="上传限速（KB/s，0 为不限速）"
                  placeholder="0"
                  @blur="onInputCommit"
                  @keydown.enter="onInputCommit"
                />
                <div class="preset-pills">
                  <button class="pill-btn" :class="{ active: !settings.maxUploadSpeed }" @click="setUploadLimitPreset(0)">不限速</button>
                  <button class="pill-btn" :class="{ active: settings.maxUploadSpeed === 2048 }" @click="setUploadLimitPreset(2048)">2M</button>
                  <button class="pill-btn" :class="{ active: settings.maxUploadSpeed === 5120 }" @click="setUploadLimitPreset(5120)">5M</button>
                </div>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">代理服务器</span>
                <span class="sg-desc">留空表示直连</span>
              </div>
              <div class="sg-control">
                <input
                  class="input"
                  v-model="settings.proxy"
                  aria-label="代理服务器"
                  placeholder="http://127.0.0.1:7890"
                  @blur="onInputCommit"
                  @keydown.enter="onInputCommit"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">单文件下载连接数</span>
                <span class="sg-desc">默认 8（范围 1–16）。修改对新建与恢复的任务生效</span>
              </div>
              <div class="sg-control">
                <input
                  class="input input-sm"
                  type="number"
                  min="1"
                  max="16"
                  v-model.number="settings.maxDownloadConnections"
                  aria-label="单文件下载连接数"
                  @blur="onInputCommit"
                  @keydown.enter="onInputCommit"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">保留传输记录</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="保留传输记录" :aria-checked="settings.keepTasks" :class="{ on: settings.keepTasks }" @click="toggle('keepTasks')"></button>
              </div>
            </div>
          </div>
        </section>

        <!-- 4. 播放 -->
        <section class="settings-group" id="sg-player">
          <header class="sg-heading"><div><h2>媒体播放</h2></div></header>
          <div class="sg-card">
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">断点续播</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="断点续播" :aria-checked="settings.playbackResume" :class="{ on: settings.playbackResume }" @click="toggle('playbackResume')"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">默认播放音量</span></div>
              <div class="sg-control">
                <input
                  type="range"
                  class="sg-range"
                  min="0"
                  max="200"
                  :value="shownVolume"
                  aria-label="默认播放音量"
                  :aria-valuetext="shownVolume + '%'"
                  @input="draftVolume = Number($event.target.value)"
                  @change="commitVolume"
                  @blur="commitVolume"
                />
                <span class="sg-value sg-value-num">{{ shownVolume }}%</span>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">默认播放倍速</span></div>
              <div class="sg-control">
                <UiSelect
                  aria-label="默认播放倍速"
                  :modelValue="prefs.defaultSpeed"
                  :options="speedOptions"
                  style="width:116px"
                  @update:modelValue="(v) => onPref('defaultSpeed', Number(v))"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">快进 / 快退步长</span></div>
              <div class="sg-control">
                <UiSelect
                  aria-label="快进或快退步长"
                  :modelValue="prefs.seekStep || 10"
                  :options="seekStepOptions"
                  style="width:116px"
                  @update:modelValue="(v) => onPref('seekStep', Number(v))"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">播放结束自动关闭</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="播放结束自动关闭" :aria-checked="prefs.autoCloseOnEnd" :class="{ on: prefs.autoCloseOnEnd }" @click="onPref('autoCloseOnEnd', !prefs.autoCloseOnEnd)"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">自动加载同名字幕</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="自动加载同名字幕" :aria-checked="prefs.autoLoadSubtitles" :class="{ on: prefs.autoLoadSubtitles }" @click="onPref('autoLoadSubtitles', !prefs.autoLoadSubtitles)"></button>
              </div>
            </div>
          </div>
        </section>

        <!-- 5. 数据与维护 -->
        <section class="settings-group" id="sg-maintenance">
          <header class="sg-heading"><div><h2>数据与维护</h2></div></header>
          <div class="sg-card">
            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">目录与页面缓存</span>
                <span class="sg-desc">缓存包含缩略图与目录快照，清理不会影响账号、文件与传输记录</span>
              </div>
              <div class="sg-control">
                <button class="btn sm" :disabled="clearingCache" @click="clearCache">
                  <span v-if="clearingCache" class="spin"></span>
                  <UiIcon v-else name="trash" :size="13" />
                  {{ clearingCache ? '清除中…' : '清除缓存' }}
                </button>
              </div>
            </div>
            <div class="sg-row">
              <div class="sg-text">
                <span class="sg-label">日志等级</span>
                <span class="sg-desc">默认 Info。排查问题时可切换为 Debug 记录详细网络请求</span>
              </div>
              <div class="sg-control">
                <UiSelect
                  aria-label="日志等级"
                  :modelValue="settings.logLevel || 'info'"
                  :options="[
                    { value: 'error', label: 'Error' },
                    { value: 'warning', label: 'Warning' },
                    { value: 'info', label: 'Info' },
                    { value: 'debug', label: 'Debug' },
                  ]"
                  style="width:116px"
                  @update:modelValue="(v) => { settings.logLevel = v; save(true) }"
                />
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text" style="min-width:0">
                <span class="sg-label">日志文件</span>
                <span class="sg-desc log-path" :title="logPath">{{ logPath || '暂无日志文件' }}</span>
              </div>
              <div class="sg-control">
                <button v-if="logPath" class="btn sm" @click="RevealInFolder(logPath)">
                  <UiIcon name="folder" :size="13" />
                  打开目录
                </button>
                <button class="btn sm" :disabled="exportingLogs" @click="exportLogs">
                  <span v-if="exportingLogs" class="spin"></span>
                  <UiIcon v-else name="download" :size="13" />
                  {{ exportingLogs ? '导出中…' : '导出' }}
                </button>
                <button class="btn sm danger" :disabled="clearingLogs" @click="clearLogs">
                  <span v-if="clearingLogs" class="spin"></span>
                  <UiIcon v-else name="trash" :size="13" />
                  {{ clearingLogs ? '清除中…' : '清除' }}
                </button>
              </div>
            </div>
          </div>
          <DiagnosticsPanel @toast="(...args) => emit('toast', ...args)" />
        </section>

        <!-- 8. 更新 -->
        <section class="settings-group" id="sg-update">
          <header class="sg-heading"><div><h2>关于与更新</h2></div></header>
          <div class="sg-card">
            <div class="sg-row"><div class="sg-text"><span class="sg-label">当前版本</span><span class="sg-desc">默认仅检查正式版更新</span></div><div class="sg-control">{{ appVersion }}</div></div>
            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">自动检查更新</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="自动检查更新" :aria-checked="settings.autoUpdate" :class="{ on: settings.autoUpdate }" @click="toggle('autoUpdate')"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">更新前确认</span></div>
              <div class="sg-control">
                <button type="button" class="switch" role="switch" aria-label="更新前确认" :aria-checked="settings.confirmUpdate" :class="{ on: settings.confirmUpdate }" @click="toggle('confirmUpdate')"></button>
              </div>
            </div>

            <div class="sg-row">
              <div class="sg-text"><span class="sg-label">检查新版本</span></div>
              <div class="sg-control">
                <button class="btn sm" @click="emit('update')">
                  <UiIcon name="refresh" :size="13" />立即检查
                </button>
              </div>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.theme-style-options { flex-wrap: wrap; }
.theme-style-card { display: flex; align-items: center; gap: 9px; min-height: 48px; padding: 8px 12px; border: 1px solid var(--control-border); border-radius: var(--radius-md); background: var(--control-bg); color: var(--text-secondary); font: inherit; font-size: 13px; cursor: pointer; transition: background-color var(--motion-fast) var(--motion-ease), color var(--motion-fast) var(--motion-ease), border-color var(--motion-fast) var(--motion-ease); }
.theme-style-card.active { border-color: var(--border-focus); color: var(--text-primary); background: var(--bg-active); }
.settings-save-error { position: sticky; top: 0; z-index: 2; display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 10px 20px; background: var(--bg-elevated); color: var(--color-error); border-bottom: 1px solid var(--border-light); overflow-wrap: anywhere; }
.settings-save-error button { flex: none; }
.theme-style-swatch { display: grid; grid-template-columns: 11px 1fr; grid-template-rows: 1fr 1fr; gap: 2px; width: 46px; height: 30px; border: 1px solid var(--border-light); border-radius: 4px; overflow: hidden; background: var(--bg-base); }
.theme-style-swatch i:first-child { grid-row: span 2; background: var(--bg-sidebar); border-right: 1px solid var(--border-light); }
.theme-style-swatch i:not(:first-child) { display: flex; align-items: center; gap: 3px; padding: 2px; background: var(--bg-surface); }
.theme-style-swatch i:last-child { background: var(--bg-active); }
.theme-style-swatch i:not(:first-child)::before { content: ''; width: 6px; height: 5px; border-radius: 1px; background: var(--ft-folder); }
.theme-style-swatch i:not(:first-child)::after { content: ''; width: 14px; height: 2px; background: var(--text-secondary); }
.theme-cards {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.theme-card {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--control-border);
  background: var(--control-bg);
  color: var(--text-secondary);
  font-size: 13px;
  cursor: pointer;
  box-shadow: 0 1px 1px color-mix(in srgb, var(--text-primary) 5%, transparent);
  transition: border-color var(--motion-fast) var(--motion-ease), background var(--motion-fast) var(--motion-ease), color var(--motion-fast) var(--motion-ease), box-shadow var(--motion-fast) var(--motion-ease), transform var(--motion-fast) var(--motion-spring);
}
.theme-card:hover {
  border-color: var(--control-border-hover);
  background: var(--bg-hover);
  color: var(--text-primary);
}
.theme-card:active { transform: scale(.98); }
.theme-card.active {
  border-color: var(--border-focus);
  background: var(--bg-active);
  color: var(--text-primary);
  font-weight: 600;
}

.preset-pills {
  display: inline-flex;
  gap: 4px;
}
.pill-btn {
  padding: 3px 10px;
  border-radius: var(--radius-full);
  border: 1px solid transparent;
  background: var(--bg-subtle);
  font-size: 11.5px; font-weight: 500;
  color: var(--text-secondary);
  cursor: pointer;
  transition: background-color var(--motion-fast) var(--motion-ease), color var(--motion-fast) var(--motion-ease), border-color var(--motion-fast) var(--motion-ease);
}
.pill-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.pill-btn.active {
  background: var(--bg-active);
  border-color: var(--control-border);
  color: var(--text-primary); font-weight: 600;
}
.settings-view :deep(.btn), .settings-view :deep(.tbtn) {
  transition: background-color var(--motion-fast) var(--motion-ease), color var(--motion-fast) var(--motion-ease), border-color var(--motion-fast) var(--motion-ease);
}
.settings-view :deep(.btn:hover), .settings-view :deep(.tbtn:hover) { box-shadow: none; }
.settings-view :deep(.btn:active), .settings-view :deep(.tbtn:active) { transform: scale(.98); }
.settings-view :deep(.btn:focus-visible), .settings-view :deep(.tbtn:focus-visible), .theme-card:focus-visible, .pill-btn:focus-visible { outline: 2px solid var(--border-focus); outline-offset: 2px; }
.sg-control-grow { flex: 1; min-width: 0; }
.sg-control-grow .input { flex: 1; min-width: 160px; }
.sg-range { width: 140px; height: 5px; cursor: pointer; accent-color: var(--color-primary); }
.sg-range::-webkit-slider-thumb {
  width: 16px; height: 16px; border: 2px solid var(--text-inverse); border-radius: 50%;
  background: var(--color-primary); box-shadow: 0 2px 5px color-mix(in srgb, var(--color-primary) 45%, transparent);
  transition: transform var(--motion-fast) var(--motion-spring);
}
.sg-range::-webkit-slider-thumb:hover { transform: scale(1.2); }
.sg-value-num { min-width: 40px; text-align: right; font-variant-numeric: tabular-nums; }
.log-path {
  display: block; max-width: 320px; overflow: hidden;
  text-overflow: ellipsis; white-space: nowrap;
}
@media (prefers-reduced-motion: reduce) {
  .theme-card, .pill-btn, .settings-view :deep(.btn), .settings-view :deep(.tbtn), .sg-range::-webkit-slider-thumb { transition-duration: 1ms; }
}
</style>
