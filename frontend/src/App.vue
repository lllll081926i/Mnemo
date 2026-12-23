<script setup>
import { ref, onMounted, computed, watch, nextTick, onBeforeUnmount, defineAsyncComponent } from 'vue'
import { notifyTransferFailure, notifyMigrateFailure, taskFailureNotice } from './task-notices'
import { listAccounts, listProviders, prewarmRootDirectories, removeAccount, onEvent, GetSettings, SaveSettings, RespondQuit, providerOf, providerMetaOf, accountName, providerIconUrl, setAccountCustomMeta as setAccountCustomMetaBackend } from './api'
import { applyAppearance, getLastDriveSelection, setLastDriveSelection, clearLastDriveSelection, getAccountAlias, getAccountCustomIcon, setAccountCustomMeta, useOrderedAccounts } from './appearance'
import WorkspaceView from './views/WorkspaceView.vue'
import { accountHealth, healthLabels, recordAccountHealth, syncAccountAuthState } from './workspace'
import { AccountRecordCounts, refreshAccountNow, forgetLoginPassword } from './api'
import AccountRail from './components/AccountRail.vue'
import AccountAvatar from './components/AccountAvatar.vue'
import UiIcon from './components/UiIcon.vue'
import appIcon from './assets/logo/icon.svg'
import Modal from './components/Modal.vue'
import ConfirmModal from './components/ConfirmModal.vue'
const UpdateModal = defineAsyncComponent(() => import('./components/UpdateModal.vue'))
const ImageCropModal = defineAsyncComponent(() => import('./components/ImageCropModal.vue'))
import { CheckUpdate } from './api'
import { debug, error, errorText, info, installGlobalErrorLogging } from './logger'
import { WindowMinimise, WindowToggleMaximise, WindowIsMaximised, Quit } from '../wailsjs/runtime/runtime'
import { createNavigationHistory, installMouseNavigation } from './navigation'
import { filterDriveIcons } from './drive-icons'
import { matchShortcut } from './shortcuts'

const tab = ref('pan')
const dualPane = ref(false)
const pageHistory = createNavigationHistory()
pageHistory.reset('pan')
let restoringPage = false
let navigationChosen = false
watch(tab, value => {
  if (!restoringPage) pageHistory.record(value)
}, { flush: 'sync' })
function navigateMouse(direction) {
  if (tab.value === 'pan' && panView.value?.navigateHistory?.(direction)) return
  const destination = pageHistory.move(direction)
  if (!destination) return
  restoringPage = true
  switchTab(destination)
  restoringPage = false
}
function mouseNavigationBlocked() {
  return !!document.querySelector('[role="dialog"], [aria-modal="true"], .modal-mask, .ctx-menu, .player-panel') || document.body.classList.contains('rail-drag-active')
}
const tabOrder = ['pan', 'transfer', 'sync', 'share', 'settings']
const TransferView = defineAsyncComponent(() => import('./views/TransferView.vue'))
const ShareView = defineAsyncComponent(() => import('./views/ShareView.vue'))
const SyncView = defineAsyncComponent(() => import('./views/SyncView.vue'))
const SettingsView = defineAsyncComponent(() => import('./views/SettingsView.vue'))
const LoginModal = defineAsyncComponent(() => import('./components/LoginModal.vue'))
const GlobalSearch = defineAsyncComponent(() => import('./components/GlobalSearch.vue'))
const QuickOpen = defineAsyncComponent(() => import('./components/QuickOpen.vue'))
const pageTrans = ref('page-slide-left')
const finishPageLeave = (_, done) => queueMicrotask(done)
const pageComponents = { pan: WorkspaceView, transfer: TransferView, sync: SyncView, share: ShareView, settings: SettingsView }
const pageComponent = computed(() => pageComponents[tab.value] || WorkspaceView)
const pageProps = computed(() => {
  if (tab.value === 'pan') return { account: current.value, accounts: orderedAccounts.value, providers: providers.value, dual: dualPane.value }
  if (tab.value === 'sync') return { account: current.value, accounts: orderedAccounts.value, providers: providers.value }
  if (tab.value === 'transfer' || tab.value === 'share') return { accounts: orderedAccounts.value, providers: providers.value }
  return {}
})
const pageListeners = computed(() => {
  const listeners = { toast, navigate: navigateTo }
  if (tab.value === 'pan') listeners.go = onPanGo
  if (tab.value === 'share') listeners.addImportAccount = provider => {
    loginProvider.value = provider
    showLogin.value = true
  }
  if (['transfer', 'sync'].includes(tab.value)) listeners.repair = repairTask
  if (tab.value === 'settings') {
    listeners.theme = applyTheme
    listeners.update = () => { pendingUpdateInfo.value = null; showUpdate.value = true }
    listeners.clearCache = clearPanCache
  }
  return listeners
})
function switchTab(key) {
	navigationChosen = true
	if (key === tab.value) return
	info('navigation', 'page switch requested', { from: tab.value, to: key })
  const ni = tabOrder.indexOf(key)
  pageTrans.value = ni >= tabOrder.indexOf(tab.value) ? 'page-slide-left' : 'page-slide-right'
  tab.value = key
}
const accounts = ref([])
const orderedAccounts = useOrderedAccounts(() => accounts.value)
const providers = ref([])
const current = ref(null)
let prewarmTargetsKey = ''
watch([accounts, providers], ([nextAccounts, nextProviders]) => {
  if (!nextAccounts.length || !nextProviders.length) return
  const targetsKey = JSON.stringify(nextAccounts
    .filter(account => account?.user_id && !account.disabled)
    .map(account => JSON.stringify([account.user_id, account.drive_id || '', providerMetaOf(account, nextProviders).rootKey || 'root']))
    .sort())
  if (targetsKey === prewarmTargetsKey) return
  prewarmTargetsKey = targetsKey
  void prewarmRootDirectories(nextAccounts, nextProviders)
}, { flush: 'post' })
const showLogin = ref(false)
const loginProvider = ref('')
const reauthAccount = ref(null)
const showQuickOpen = ref(false)
const showSearch = ref(false)
const checkingAccount = ref(false)
async function checkAccount() {
  if (!infoAcc.value || checkingAccount.value) return
  const acc = infoAcc.value
  checkingAccount.value = true
  try { await refreshAccountNow(acc.user_id); recordAccountHealth(acc.user_id); refresh() }
  catch (error) { recordAccountHealth(acc.user_id, error) }
  finally { checkingAccount.value = false }
}
async function navigateTo(location) {
  const acc = accounts.value.find(a => a.user_id === location.userId)
  if (!acc) { toast('账号已移除，请重新添加', 'warn'); return }
  if (location.driveId && acc.drive_id !== location.driveId) { toast('网盘空间已变更，无法打开原记录', 'warn'); return }
  await select(acc); switchTab('pan')
  await nextTick()
  // The page transition can defer mounting until its previous page leaves.
  for (let attempt = 0; attempt < 20 && !panView.value; attempt++) await new Promise(resolve => setTimeout(resolve, 30))
  try { await panView.value?.navigate(location) }
  catch (error) { toast(String(error), 'warn') }
}
function repairTask(request) {
  if (request?.action === 'network_settings') { switchTab('settings'); return }
  if (request?.action !== 'reauthorize') return
  const account = accounts.value.find(item => item.user_id === request.userId)
  if (!account) { toast('原账号已移除，请先核对任务所属账号', 'warn'); return }
  openReauthorization(account)
}
function confirmForgetPassword(account) {
  infoAcc.value = null
  askConfirm('移除「' + accountName(account) + '」在本机保存的登录密码？当前会话和网盘文件将保留。登录过期后可能需要手动输入密码。', async () => {
    try {
      await forgetLoginPassword(account.user_id)
      await refresh()
      toast('已移除本机登录密码', 'success')
    } catch { toast('移除密码失败，请检查本机账号存储', 'error') }
  }, { title: '忘记密码', okText: '忘记密码', danger: true })
}
function openReauthorization(account) {
  if (!account) return
  reauthAccount.value = account
  loginProvider.value = providerOf(account.user_id)
  infoAcc.value = null
  showLogin.value = true
}
const showUpdate = ref(false)
const pendingUpdateInfo = ref(null)
const infoAcc = ref(null)
const renameAcc = ref(null)
const renameName = ref('')
const renameIcon = ref('')
const renameBusy = ref(false)
const showPresetIcons = ref(false)
const cropImageSrc = ref('')
const cropIsSvg = ref(false)
const fileInputRef = ref(null)

const presetIconQuery = ref('')
const presetIcons = computed(() => filterDriveIcons(presetIconQuery.value))
const windowMaximized = ref(false)
const curTheme = ref('system')
let themeChosen = false
const isDark = ref(false)
applyAppearance('system') // 防启动闪白，随后以设置为准
isDark.value = document.documentElement.classList.contains('dark')

function closeUpdateModal() {
  showUpdate.value = false
  pendingUpdateInfo.value = null
}

function quickToggleTheme() {
  applyTheme(isDark.value ? 'light' : 'dark')
  saveThemePref()
}
function windowMinimise() {
  try { WindowMinimise() } catch { /* browser preview */ }
}
function syncWindowMaximised() {
  try {
    Promise.resolve(WindowIsMaximised?.()).then((v) => {
      if (!startupDisposed && typeof v === 'boolean') windowMaximized.value = v
    }).catch(() => {})
  } catch { /* browser preview */ }
}
function windowToggleMaximise() {
  try {
    WindowToggleMaximise()
    windowMaximized.value = !windowMaximized.value
    syncWindowMaximised()
  } catch { /* browser preview */ }
}
function windowQuit() {
  // Wails routes Quit through OnBeforeClose. The backend is the single source
  // of truth for deciding whether to hide to tray or terminate the process.
  try {
    Quit()
  } catch (err) {
    error('window', 'window close request failed', { error: errorText(err) })
    window.close?.()
  }
}
async function saveThemePref() {
  try {
    const s = (await GetSettings()) || {}
    s.theme = curTheme.value
    await SaveSettings(s)
  } catch { /* 静默 */ }
}
const toasts = ref([])
const confirmDialog = ref(null)
const quitDialog = ref(null)
const quitBusy = ref(false)
let stopQuitConfirmation = null
async function respondQuit(confirmed) {
  if (quitBusy.value || quitDialog.value === null) return
  quitBusy.value = true
  try {
    await RespondQuit(confirmed)
    quitDialog.value = null
  } catch (err) {
    toast(`退出操作失败：${errorText(err)}`, 'error')
  } finally {
    quitBusy.value = false
  }
}
function askConfirm(message, onOk, opts) {
  confirmDialog.value = { message, onOk, okText: opts?.okText || '确定', cancelText: opts?.cancelText || '取消', danger: opts?.danger || false, title: opts?.title || '确认操作' }
}
function closeConfirm() { confirmDialog.value = null }
function handleConfirmOk() {
  if (!confirmDialog.value) return
  const cb = confirmDialog.value.onOk
  closeConfirm()
  if (typeof cb === 'function') cb()
}
const tabs = [
  { key: 'pan', label: '网盘', icon: 'drive' },
  { key: 'transfer', label: '传输', icon: 'transfer' },
  { key: 'sync', label: '同步', icon: 'refresh' },
  { key: 'share', label: '分享', icon: 'share' },
]

const panView = ref(null)

const globalQuery = ref('')
function openGlobalSearch() { showSearch.value = true }

let refreshEpoch = 0
function refresh() {
  const my = ++refreshEpoch
  listAccounts().then((list) => {
    if (my !== refreshEpoch) return
    accounts.value = list || []
    syncAccountAuthState(accounts.value)
    if (infoAcc.value) {
      const updatedInfo = accounts.value.find((a) => a.user_id === infoAcc.value.user_id)
      if (updatedInfo) infoAcc.value = updatedInfo
    }
    const available = orderedAccounts.value
    if (current.value) {
      const found = available.find((a) => a.user_id === current.value.user_id)
      current.value = found || available[0] || null
    } else if (available.length) {
      const saved = getLastDriveSelection()
      const preferred = saved
        ? (available.find((a) => a.user_id === saved.userId && (!saved.driveId || a.drive_id === saved.driveId)) ||
          available.find((a) => a.user_id === saved.userId))
        : null
      current.value = preferred || available[0]
    }
    if (current.value) {
      setLastDriveSelection(current.value.user_id, current.value.drive_id)
    }
  }).catch(() => {})
}

async function select(acc) {
  if (!acc) return
  navigationChosen = true
  const sameAccount = current.value?.user_id === acc.user_id && current.value?.drive_id === acc.drive_id
  current.value = acc
  setLastDriveSelection(acc.user_id, acc.drive_id)
  await nextTick()
  if (current.value?.user_id !== acc.user_id || current.value?.drive_id !== acc.drive_id) return
  panView.value?.selectAccount?.(sameAccount)
}

function onPanGo(target) {
  if (target === 'login') showLogin.value = true
  else switchTab(target)
}

function handleAccountExpired(event) {
  const userId = String(event?.userId || '')
  const provider = String(event?.provider || '')
  const meta = providers.value.find(item => item.ID === provider)
  const providerName = meta?.Meta?.label || provider || '网盘'
  const account = String(event?.accountName || '').trim()
  // Expired credentials do not remove a persisted account. Keep the selected
  // drive, task history and bookmarks so a later login can reuse the ID.
  if (userId) accountHealth[userId] = { status: 'auth', message: '登录凭据已过期，请重新授权', checkedAt: Date.now() }
  refresh()
  const subject = account ? `「${account}」` : '该账号'
  toast(`${providerName}${subject} 登录已失效；账号及任务已保留，请重新登录授权。`, 'warn')
}

function closeLogin() {
  showLogin.value = false
  loginProvider.value = ''
  reauthAccount.value = null
}

function clearPanCache() {
  panView.value?.clearCache?.()
  // ClearCache intentionally removes every account snapshot. Rebuild missing
  // root first pages immediately so switching accounts stays instant.
  void prewarmRootDirectories(accounts.value, providers.value)
}

function providerLabel(acc) {
  const p = providers.value.find((x) => x.ID === providerOf(acc.user_id))
  return p ? p.Meta.label : providerOf(acc.user_id)
}

async function remove(acc) {
  let counts
  try { counts = await AccountRecordCounts(acc.user_id) }
  catch { toast('未能统计本机记录。移除后部分记录可能需要单独清理。', 'warn') }
  const details = counts ? '本机删除记录 ' + counts.deletions + ' 条、已结束的分享转存记录 ' + counts.finished + ' 条。保留待核对转存记录 ' + counts.pending + ' 条' : '本机删除记录和已结束的分享转存记录。保留待核对转存记录'
  const binWarning = counts?.managed ? `将丢失 ${counts.managed} 项 Mnemo 回收站的原位置记录。云端文件仍保留在回收站文件夹，可手动移回。` : ''
  askConfirm(`${binWarning}确定移除账号「${accountName(acc)}」？将清除登录信息、目录缓存、${details}、本地任务和设置。网盘文件不受影响。`, async () => {
    try {
      await removeAccount(acc.user_id)
      if (current.value && current.value.user_id === acc.user_id) current.value = null
      const saved = getLastDriveSelection()
      if (saved && saved.userId === acc.user_id) clearLastDriveSelection()
      refresh()
      toast('账号已移除', 'success')
    } catch (e) { await refresh(); toast(String(e), 'error') }
  }, { danger: true, title: '移除账号' })
}

function openRename(acc) {
  if (!acc) return
  renameAcc.value = acc
  renameName.value = acc.custom_name || getAccountAlias(acc.user_id) || ''
  renameIcon.value = acc.custom_icon || getAccountCustomIcon(acc.user_id) || ''
  presetIconQuery.value = ''
  showPresetIcons.value = true
}

const MAX_CUSTOM_ICON_BYTES = 2 * 1024 * 1024
function onIconFileSelected(e) {
  const file = e.target.files?.[0]
  if (!file) return
  if (file.size > MAX_CUSTOM_ICON_BYTES) {
    toast('图标文件不能超过 2 MB，请选择更小的图片', 'warn')
    if (fileInputRef.value) fileInputRef.value.value = ''
    return
  }
  const isSvg = file.type === 'image/svg+xml' || file.name.toLowerCase().endsWith('.svg')
  const reader = new FileReader()
  reader.onload = () => {
    cropIsSvg.value = isSvg
    cropImageSrc.value = String(reader.result || '')
    if (fileInputRef.value) fileInputRef.value.value = ''
  }
  reader.onerror = () => {
    toast('读取图标文件失败，请重试', 'error')
    if (fileInputRef.value) fileInputRef.value.value = ''
  }
  reader.readAsDataURL(file)
}

function onCropConfirm(croppedDataUrl) {
  renameIcon.value = croppedDataUrl
  cropImageSrc.value = ''
}

async function saveRename() {
  if (!renameAcc.value || renameBusy.value) return
  renameBusy.value = true
  try {
    const uid = renameAcc.value.user_id
    const alias = renameName.value.trim()
    const icon = renameIcon.value
    // 后端保存成功后再更新界面，避免失败时误报成功。
    await setAccountCustomMetaBackend(uid, alias, icon)
    setAccountCustomMeta(uid, alias, icon)
    // 强制触发一次账号列表浅拷贝以便全局响应式刷新
    accounts.value = accounts.value.map((a) => (a.user_id === uid ? { ...a, custom_name: alias, custom_icon: icon } : a))
    if (current.value?.user_id === uid) current.value = { ...current.value, custom_name: alias, custom_icon: icon }
    renameAcc.value = null
    toast('账号设置已更新', 'success')
  } catch (e) {
    toast(String(e), 'error')
  } finally {
    renameBusy.value = false
  }
}

const toastTimers = new Map()
function toast(msg, type = '', action = null) {
  const message = String(msg ?? '')
  const id = Date.now() + Math.random()
  const normalizedType = ['success', 'error', 'warn', 'info'].includes(type) ? type : 'info'
  const duplicate = toasts.value.find((item) => Date.now() - item.createdAt < 5000 && item.type === normalizedType && JSON.stringify(item.action) === JSON.stringify(action) && (
    item.msg === message || message.includes(item.msg) || item.msg.includes(message)
  ))
  if (duplicate) return duplicate.id
  const labels = { success: '已完成', error: '操作失败', warn: '需要注意', info: '提示' }
  const item = { id, msg: message, type: normalizedType, label: labels[normalizedType], createdAt: Date.now(), action: action?.repair || action?.tab === 'transfer' ? action : null }
  while (toasts.value.length >= 5) {
    const oldest = toasts.value[0]
    if (oldest) dismissToast(oldest.id)
    else break
  }
  toasts.value.push(item)
  const lifetime = item.action ? 6500 : normalizedType === 'error' ? 6500 : 3600
  toastTimers.set(id, setTimeout(() => dismissToast(id), lifetime))
  return id
}

function dismissToast(id) {
  const timer = toastTimers.get(id)
  if (timer !== undefined) {
    clearTimeout(timer)
    toastTimers.delete(id)
  }
  toasts.value = toasts.value.filter((t) => t.id !== id)
}

function onToastAction(item) {
  if (item.action?.tab === 'transfer') switchTab('transfer')
  if (item.action?.repair) repairTask({ action: item.action.repair, userId: item.action.userId })
  dismissToast(item.id)
}

function applyTheme(theme) {
  themeChosen = true
  curTheme.value = theme || 'system'
  applyAppearance(curTheme.value)
  isDark.value = document.documentElement.classList.contains('dark')
}

function onKey(e) {
  if (e.defaultPrevented || e.repeat) return
  const shortcut = matchShortcut(e)
  if (!shortcut) return
  const dialogOpen = !!document.querySelector('[role="dialog"]')
  switch (shortcut.id) {
    case 'global:dual-pane':
      if (tab.value !== 'pan' || dialogOpen) return
      dualPane.value = !dualPane.value
      break
    case 'global:search':
      if (dialogOpen && !showSearch.value && !showQuickOpen.value) return
      e.preventDefault()
      showQuickOpen.value = false
      showSearch.value = true
      return
    case 'global:quick-open':
      if (dialogOpen && !showQuickOpen.value && !showSearch.value) return
      e.preventDefault()
      showSearch.value = false
      showQuickOpen.value = !showQuickOpen.value
      return
    default:
      if (dialogOpen) return
      if (shortcut.scope === 'global' && shortcut.id.startsWith('switch:')) { switchTab(shortcut.id.slice(7)); e.preventDefault() }
      return
  }
  e.preventDefault()
}

function preventNativeContextMenu(e) {
  // Keep the native menu for text editing, but never expose the browser menu in the app shell.
  const target = e.target
  if (target && target.closest && target.closest('input, textarea, select, [contenteditable="true"]')) return
  e.preventDefault()
}

async function waitForPanView() {
  await nextTick()
  for (let attempt = 0; attempt < 20 && !panView.value; attempt++) {
    await new Promise(resolve => setTimeout(resolve, 25))
  }
  return panView.value
}

async function onQuickAction(action) {
  if (action === 'toggle-theme') quickToggleTheme()
  else if (action === 'toggle-dual') {
    switchTab('pan')
    dualPane.value = !dualPane.value
  } else if (action === 'add-account') {
    showLogin.value = true
  } else if (action === 'global-search') {
    showSearch.value = true
  } else if (action === 'check-update') {
    pendingUpdateInfo.value = null
    showUpdate.value = true
  } else if (action === 'refresh') {
    switchTab('pan')
    ;(await waitForPanView())?.refresh?.()
  } else if (action === 'mkdir') {
    switchTab('pan')
    ;(await waitForPanView())?.openMkdirModal?.()
  } else if (action === 'upload') {
    switchTab('pan')
    ;(await waitForPanView())?.openUploadModal?.()
  }
}

const notifiedTransfers = new Set()
function onTransferNotice(event) {
  notifyTransferFailure(event)
  const task = event?.task
  if (!task?.id || task.status !== 'completed' || task.groupId || tab.value === 'transfer') return
  const key = `${event.kind}:${task.id}`
  if (notifiedTransfers.has(key)) return
  notifiedTransfers.add(key)
  if (notifiedTransfers.size > 200) notifiedTransfers.delete(notifiedTransfers.values().next().value)
  if (event.kind === 'download' || event.kind === 'upload') {
    toast(`${event.kind === 'download' ? '下载' : '上传'}完成：${task.name || '文件'}`, 'success', { tab: 'transfer' })
  }
}

let startupDisposed = false
let updateTimer = null
async function loadStartupSettings() {
  let autoUpdateEnabled = true
  try {
    const settings = await GetSettings()
    if (startupDisposed) return
    if (settings) {
      if (!themeChosen) applyTheme(settings.theme || 'system')
      if (!navigationChosen && pageComponents[settings.defaultTab]) tab.value = settings.defaultTab
      autoUpdateEnabled = settings.autoUpdate !== false
    }
  } catch { /* 设置不可用时保留当前界面 */ }
  if (startupDisposed || !autoUpdateEnabled) return
  updateTimer = setTimeout(async () => {
    try {
      const update = await CheckUpdate()
      if (!startupDisposed && update?.available) {
        pendingUpdateInfo.value = update
        showUpdate.value = true
      }
    } catch { /* 静默更新检查失败不打断操作 */ }
  }, 3000)
}

onMounted(() => {
	stopQuitConfirmation = onEvent('app:quit-confirm', (active) => { quitDialog.value = Number(active) || 0 })
	const removeMouseNavigation = installMouseNavigation(window, navigateMouse, mouseNavigationBlocked)
	info('app', 'frontend mounted')
	window.addEventListener('contextmenu', preventNativeContextMenu, true)
	const onDriveNotice = (event) => {
	  const notice = event?.detail
	  if (notice?.message) toast(notice.message, notice.type || 'error', notice.action)
	}
	window.addEventListener('mnemo:drive-notice', onDriveNotice)
	const removeGlobalErrorLogging = installGlobalErrorLogging()
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', syncWindowMaximised)
  syncWindowMaximised()
  const mq = window.matchMedia('(prefers-color-scheme: dark)')
  const onScheme = () => applyAppearance(curTheme.value)
  mq.addEventListener('change', onScheme)
  const offFns = [
    onEvent('account:changed', refresh),
    onEvent('account:expired', handleAccountExpired),
    onEvent('app:ready', refresh),
    onEvent('transfer:event', onTransferNotice),
    onEvent('migrate:progress', notifyMigrateFailure),
    onEvent('upload:warning', (event) => {
      const notice = taskFailureNotice('', '上传文件', event?.issue, { userId: event?.userId })
      toast(notice.message, notice.type, notice.action)
    }),
    onEvent('upload:scan-error', (ev) => toast(String(ev?.error || '上传文件扫描失败，请重新选择文件'), 'error')),
    onEvent('offline:history-error', (ev) => toast(String(ev?.error || '云离线任务已提交，但本地记录保存失败'), 'warn')),
    onEvent('share:history-error', (ev) => {
      error('share', 'share history persistence failed', { error: errorText(ev?.error) })
      toast('分享已创建，但本地记录保存失败', 'warn')
    }),
    // 原生传输悬浮窗点击/菜单「显示主窗口」时跳到传输页
    onEvent('nav:tab', (key) => { if (typeof key === 'string' && tabOrder.includes(key)) switchTab(key) }),
  ]
	cleanupFns = () => {
		removeMouseNavigation()
		removeGlobalErrorLogging()
    window.removeEventListener('keydown', onKey)
    window.removeEventListener('resize', syncWindowMaximised)
    window.removeEventListener('contextmenu', preventNativeContextMenu, true)
		window.removeEventListener('mnemo:drive-notice', onDriveNotice)
    mq.removeEventListener('change', onScheme)
    offFns.forEach((fn) => { try { fn && fn() } catch { /* noop */ } })
	}
  listProviders().then((list) => { if (!startupDisposed) providers.value = list || [] }).catch(() => {})
  refresh()
  void loadStartupSettings()
	debug('app', 'frontend initialization tasks scheduled')
})
let cleanupFns = null
onBeforeUnmount(() => {
  startupDisposed = true
  ++refreshEpoch
  clearTimeout(updateTimer)
  for (const timer of toastTimers.values()) clearTimeout(timer)
  toastTimers.clear()
  stopQuitConfirmation?.()
  cleanupFns?.()
})
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="app-brand">
        <img class="app-brand-icon" :src="appIcon" alt="" aria-hidden="true" draggable="false" />
        <span>Mnemo</span>
      </div>
      <span class="title-divider" aria-hidden="true"></span>
      <nav class="top-tabs" :class="{ 'has-active-tab': tab !== 'settings' }" :style="{ '--active-tab': Math.min(tabOrder.indexOf(tab), tabs.length - 1) }" aria-label="主导航">
        <button
          v-for="t in tabs"
          :key="t.key"
          class="top-tab"
          :title="t.label"
          :aria-label="t.label"
          :class="{ active: tab === t.key }"
          :aria-current="tab === t.key ? 'page' : undefined"
          @click="switchTab(t.key)"
        ><UiIcon :name="t.icon" :size="16" /><span>{{ t.label }}</span></button>
      </nav>
      <div class="spacer"></div>
      <form class="top-search" role="search" @submit.prevent="openGlobalSearch">
        <UiIcon name="search" :size="15" />
        <input v-model="globalQuery" aria-label="跨盘搜索本机缓存" placeholder="跨盘搜缓存…" aria-keyshortcuts="Control+Shift+F Meta+Shift+F" />
        <button type="submit" title="跨盘搜索本机缓存" aria-label="跨盘搜索本机缓存"><UiIcon name="chevron-right" :size="14" /></button>
      </form>
      <button class="icon-btn" :class="{ active: showQuickOpen }" title="快捷命令面板 (Ctrl+P)" aria-label="快捷命令面板 (Ctrl+P)" aria-keyshortcuts="Control+P Meta+P" :aria-expanded="showQuickOpen" @click="showQuickOpen = true"><UiIcon name="command" :size="16" /></button>
      <button v-if="tab === 'pan'" class="icon-btn" :class="{ active: dualPane }" :title="dualPane ? '切换单栏' : '切换双栏'" :aria-label="dualPane ? '切换单栏' : '切换双栏'" aria-keyshortcuts="Control+Backslash Meta+Backslash" :aria-pressed="dualPane" @click="dualPane = !dualPane"><UiIcon :name="dualPane ? 'columns' : 'single-pane'" :size="17" /></button>
      <button class="icon-btn" :class="{ active: tab === 'settings' }" title="设置 (Alt+5)" aria-label="设置 (Alt+5)" :aria-current="tab === 'settings' ? 'page' : undefined" @click="switchTab('settings')"><UiIcon name="settings" :size="17" /></button>
      <AccountAvatar v-if="current" class="topbar-account" :account="current" :providers="providers" />
      <div class="window-actions" aria-label="窗口控制">
        <button class="window-btn" type="button" title="最小化" aria-label="最小化窗口" @click="windowMinimise"><UiIcon name="window-minimize" :size="13" /></button>
        <button class="window-btn" type="button" :title="windowMaximized ? '还原窗口' : '最大化'" :aria-label="windowMaximized ? '还原窗口' : '最大化窗口'" @click="windowToggleMaximise"><UiIcon :name="windowMaximized ? 'window-restore' : 'window-maximize'" :size="13" /></button>
        <button class="window-btn window-close" type="button" title="关闭窗口" aria-label="关闭窗口" @click="windowQuit"><UiIcon name="close" :size="14" /></button>
      </div>
    </header>

    <div class="app-body">
      <AccountRail
        v-show="tab === 'pan'"
        :accounts="orderedAccounts"
        :providers="providers"
        :current="current"
        @select="select"
        @add="showLogin = true"
        @remove="remove"
        @info="infoAcc = $event"
        @rename="openRename"
        @reauthorize="openReauthorization"
        @toast="toast"
      />
      <main class="page-host">
        <transition :name="pageTrans" mode="out-in" @leave="finishPageLeave">
          <KeepAlive :max="4">
            <component
              :is="pageComponent"
              :key="tab"
              class="page-view"
              :ref="tab === 'pan' ? 'panView' : undefined"
              v-bind="pageProps"
              v-on="pageListeners"
            />
          </KeepAlive>
        </transition>
      </main>
    </div>

    <LoginModal v-if="showLogin" :key="reauthAccount?.user_id || 'new'" :providers="providers" :initial-provider="loginProvider" :reauth-account="reauthAccount" @close="closeLogin" @toast="toast" />
    <GlobalSearch v-if="showSearch" :initial-query="globalQuery" :accounts="orderedAccounts" :providers="providers" @close="showSearch = false" @navigate="navigateTo" />

    <QuickOpen
      :show="showQuickOpen"
      :accounts="orderedAccounts"
      :providers="providers"
      :current-account="current"
      @close="showQuickOpen = false"
      @select-tab="switchTab"
      @select-account="select"
      @action="onQuickAction"
      @navigate="navigateTo"
    />

    <Modal v-if="infoAcc" title="账号信息" width="420px" @close="infoAcc = null">
      <div class="kv-row"><span class="kv-label">状态</span><span>{{ healthLabels[accountHealth[infoAcc.user_id]?.status] || '未检查' }}</span></div>
      <p v-if="accountHealth[infoAcc.user_id]?.checkedAt" class="hint">最近检查：{{ new Date(accountHealth[infoAcc.user_id].checkedAt).toLocaleString() }}</p>
      <p v-if="accountHealth[infoAcc.user_id]?.message" class="form-error" role="alert">{{ accountHealth[infoAcc.user_id].message }}</p>
      <div class="panel-row" style="margin: 10px 0 12px; gap: 8px;"><button class="btn sm" :disabled="checkingAccount" @click="checkAccount">{{ checkingAccount ? '检查中…' : '检查' }}</button><button v-if="infoAcc.password_login || infoAcc.auth_state === 'reauth_required' || accountHealth[infoAcc.user_id]?.status === 'auth'" class="btn sm primary" @click="openReauthorization(infoAcc)">重新登录</button><button v-if="accountHealth[infoAcc.user_id]?.status === 'network'" class="btn sm" @click="infoAcc = null; switchTab('settings')">网络设置</button></div>
      <div v-if="infoAcc.password_login" class="kv-row">
        <span class="kv-label">本机密码</span>
        <span>{{ infoAcc.has_saved_login ? '已加密保存' : infoAcc.has_legacy_password ? '旧版会话中已保留' : '未保存' }}</span>
        <button v-if="infoAcc.has_saved_login || infoAcc.has_legacy_password" class="btn sm" @click="confirmForgetPassword(infoAcc)">忘记密码</button>
      </div>
      <div class="kv-row"><span class="kv-label">账号</span><span style="user-select:text">{{ accountName(infoAcc) }}</span></div>
      <div class="kv-row"><span class="kv-label">网盘</span><span>{{ providerLabel(infoAcc) }}</span></div>
      <div class="kv-row" v-if="infoAcc.usage && (infoAcc.usage.size || infoAcc.usage.type === 'unlimited')">
        <span class="kv-label">容量</span><span>{{ infoAcc.usage.type === 'unlimited' ? (infoAcc.usage.used ? `${infoAcc.usage.usedStr} / 不限量` : '空间不限量') : `${infoAcc.usage.usedStr} / ${infoAcc.usage.sizeStr}` }}</span>
      </div>
      <div class="kv-row" v-if="infoAcc.family_usage && infoAcc.family_usage.size">
        <span class="kv-label">家庭云</span><span>{{ infoAcc.family_usage.usedStr }} / {{ infoAcc.family_usage.sizeStr }}</span>
      </div>
      <div class="kv-row" v-if="infoAcc.download_quota && infoAcc.download_quota.size">
        <span class="kv-label">今日下载</span><span>{{ infoAcc.download_quota.usedStr }} / {{ infoAcc.download_quota.sizeStr }}</span>
      </div>
      <div class="kv-row" v-if="infoAcc.monthly_download_quota && infoAcc.monthly_download_quota.size">
        <span class="kv-label">本月下载</span><span>{{ infoAcc.monthly_download_quota.usedStr }} / {{ infoAcc.monthly_download_quota.sizeStr }}</span>
      </div>
      <div class="kv-row" v-if="infoAcc.token && infoAcc.token.vipname">
        <span class="kv-label">会员</span><span class="badge primary">{{ infoAcc.token.vipname }}</span>
      </div>
      <div class="kv-row"><span class="kv-label">账号 ID</span><span style="user-select:text;font-size: 12px;color:var(--text-tertiary)">{{ infoAcc.user_id }}</span></div>
      <template #actions>
        <button class="btn primary" @click="infoAcc = null">关闭</button>
      </template>
    </Modal>

    <!-- 账号外观编辑二级弹窗 -->
    <Modal v-if="renameAcc" title="自定义" width="480px" @close="!renameBusy && (renameAcc = null)">
      <div class="custom-acc-form">
        <div class="field">
          <label>显示名称</label>
          <input
            v-model="renameName"
            class="input"
            maxlength="40"
            placeholder="留空则使用默认账号名称"
            autofocus
            @keyup.enter="saveRename"
          />
        </div>

        <div class="field">
          <label>网盘图标</label>
          <div class="acc-icon-selector">
            <!-- 当前选中的预览图 -->
            <div class="acc-icon-preview">
              <img v-if="renameIcon" :src="providerIconUrl(renameIcon)" alt="" />
              <img v-else :src="providerIconUrl(providerMetaOf(renameAcc, providers))" alt="" />
            </div>

            <!-- 图标操作按钮组 -->
            <div class="acc-icon-actions">
              <input
                ref="fileInputRef"
                type="file"
                accept="image/*,.svg"
                style="display: none"
                @change="onIconFileSelected"
              />
              <button class="btn sm" type="button" @click="fileInputRef?.click()">
                <UiIcon name="camera" :size="13" />
                <span>上传图标</span>
              </button>
              <button class="btn sm" type="button" @click="showPresetIcons = !showPresetIcons">
                <UiIcon name="grid" :size="13" />
                <span>{{ showPresetIcons ? '收起预设图标' : '选择预设图标' }}</span>
              </button>
              <button
                v-if="renameIcon"
                class="btn sm"
                type="button"
                title="恢复为该网盘的默认图标"
                @click="renameIcon = ''"
              >
                恢复默认
              </button>
            </div>
          </div>

          <!-- 内置预设图标网格展开 -->
          <input v-if="showPresetIcons" v-model="presetIconQuery" class="input preset-icons-search" aria-label="搜索网盘图标" placeholder="搜索网盘或存储服务…" />
          <div v-if="showPresetIcons" class="preset-icons-grid">
            <button
              v-for="p in presetIcons"
              :key="p.id"
              type="button"
              class="preset-icon-chip"
              :class="{ active: renameIcon === p.id || (!renameIcon && providerMetaOf(renameAcc, providers).icon === 'drive-icons/' + p.id) }"
              :title="p.label"
              :aria-label="p.label"
              @click="renameIcon = p.id; showPresetIcons = false"
            >
              <img :src="providerIconUrl(p.id)" alt="" aria-hidden="true" />
              <span>{{ p.label }}</span>
            </button>
            <p v-if="!presetIcons.length" class="preset-icons-empty" role="status">没有匹配的图标</p>
          </div>
        </div>
      </div>

      <template #actions>
        <button class="btn" type="button" :disabled="renameBusy" @click="renameAcc = null">取消</button>
        <button class="btn primary" type="button" :disabled="renameBusy" @click="saveRename">
          <span v-if="renameBusy" class="spin spin-on-primary"></span>
          {{ renameBusy ? '保存中…' : '保存' }}
        </button>
      </template>
    </Modal>

    <!-- 图片/SVG 裁剪弹窗 -->
    <ImageCropModal
      v-if="cropImageSrc"
      :src="cropImageSrc"
      :is-svg="cropIsSvg"
      @confirm="onCropConfirm"
      @cancel="cropImageSrc = ''"
    />

    <!-- 全局正下方药丸长条通知 (Toast Pills) -->
    <transition-group name="toast-list" tag="div" class="toast-wrap" role="status" aria-live="polite">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="t.type" role="alert">
        <span class="t-icon" aria-hidden="true">
          <UiIcon
            :name="t.type === 'success' ? 'check' : (t.type === 'error' ? 'close' : (t.type === 'warn' ? 'warning' : 'info'))"
            :size="13"
          />
        </span>
        <span class="t-message" :title="t.msg">{{ t.msg }}</span>
        <button v-if="t.action" class="toast-action" type="button" @click="onToastAction(t)">{{ t.action.label }}</button>
        <button class="toast-close" type="button" title="关闭通知" aria-label="关闭通知" @click="dismissToast(t.id)">
          <UiIcon name="close" :size="11" />
        </button>
      </div>
    </transition-group>

    <ConfirmModal v-if="confirmDialog" :title="confirmDialog.title" :message="confirmDialog.message" :okText="confirmDialog.okText" :cancel-text="confirmDialog.cancelText" :danger="confirmDialog.danger" @ok="handleConfirmOk" @cancel="closeConfirm" />
    <ConfirmModal v-if="quitDialog !== null" title="退出 Mnemo" :message="`还有 ${quitDialog} 个下载任务正在进行。退出后任务将暂停，下次启动可继续。确定退出？`" ok-text="退出应用" cancel-text="继续下载" :busy="quitBusy" danger @ok="respondQuit(true)" @cancel="respondQuit(false)" />
    <UpdateModal v-if="showUpdate" :initial-info="pendingUpdateInfo" @close="closeUpdateModal" />
  </div>
</template>
