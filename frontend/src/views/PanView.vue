<script setup>
import { ref, shallowRef, computed, watch, onMounted, onBeforeUnmount, onActivated, onDeactivated, nextTick, defineAsyncComponent, useId } from 'vue'
import {
  listDir, listDirSilently, listTrash, search, mkdir, rename, trash, remove, restore,
  move, copy, createShare, uploadFiles, validateUploadFiles, migrateFiles, PreviewMigration, download, downloadFolder,
  AddFavorite, RemoveFavorite, ListFavorites, ListMigrateJobs, OfflineDownload, PickDirectory, PickFiles,
  formatBytes, formatTime, formatTimeParts, iconOf, extOf, openKindOf, copyText,
  capsOf, providerMetaOf, providerOf, accountName, providerIconUrl, GetDirectoryCache, SaveDirectoryCache, DeleteDirectoryCache, OpenBrowser,
  openTrashWebsite as openTrashWebsiteApi, listManagedTrash, changeManagedTrash, checkCloudDeletions, listDeletionHistory, restoreDeletionHistory, previewEnterpriseTrash, clearDeletionHistory,
  openPreviewWindow, onEvent, CloudRevision, ExportFile, openCloudEditor,
} from '../api'
import ContextMenu from '../components/ContextMenu.vue'
import DropdownBtn from '../components/DropdownBtn.vue'
import Modal from '../components/Modal.vue'
import ConfirmModal from '../components/ConfirmModal.vue'
import UiIcon from '../components/UiIcon.vue'
import FileThumbnail from '../components/FileThumbnail.vue'
import UiSelect from '../components/UiSelect.vue'
import TreeNode from '../components/TreeNode.vue'
import FileColumns from '../components/FileColumns.vue'
import { compareFileNames, sortedDirectories } from '../file-order'
import DragDropZone from '../components/DragDropZone.vue'
const SelectDirModal = defineAsyncComponent(() => import('../components/SelectDirModal.vue'))
const RenameMultiModal = defineAsyncComponent(() => import('../components/RenameMultiModal.vue'))
const SharePrivacyNotice = defineAsyncComponent(() => import('../components/SharePrivacyNotice.vue'))
const DeletionHistory = defineAsyncComponent(() => import('../components/DeletionHistory.vue'))
const showDeletionHistory = ref(false)
async function openTrashWebsite() {
  try { await openTrashWebsiteApi(uid.value, did.value) }
  catch (failure) { emit('toast', String(failure), 'error') }
}

// ---------- 集成回收站（本地删除记录 + OneDrive 企业一级回收站） ----------
const integratedTrashRecords = ref([])
const integratedTrashBusy = ref(false)
const integratedTrashError = ref('')
const restoreError = ref('')
let trashGeneration = 0
const enterpriseTrashSnapshot = ref(null)
const hasIntegratedTrash = computed(() => !caps.value.trashView && !!(caps.value.localDeletionHistory || caps.value.trashWebUrl))
const hasAnyTrashEntry = computed(() => !!(caps.value.trashView || caps.value.localDeletionHistory || caps.value.trashWebUrl))
const isEnterpriseOneDrive = computed(() => ['business', 'documentLibrary'].includes(props.account?.token?.provider_drive_type))
const deletionStatusText = (status) => ({ delete_pending: '删除中', delete_unknown: '删除状态未知', deleted: '已删除', cloud_deleted: '云端已删除', restore_pending: '恢复中', restore_unknown: '恢复状态未知', restored: '已恢复' }[status] || '状态未知')

const managedRecords = ref([])
const managedError = ref('')
const trashQuery = ref('')
const trashChoice = ref(null)
const matchesTrash = item => !trashQuery.value.trim() || String(item.name || '').toLowerCase().includes(trashQuery.value.trim().toLowerCase())
const visibleManaged = computed(() => managedRecords.value.filter(matchesTrash))
const visibleNative = computed(() => integratedTrashRecords.value.filter(matchesTrash))
const visibleEnterprise = computed(() => (enterpriseTrashSnapshot.value?.items || []).filter(matchesTrash))

async function loadIntegratedTrash() {
  if (!uid.value || !did.value || integratedTrashBusy.value) return
  const generation = trashGeneration
  const user = uid.value, drive = did.value
  integratedTrashBusy.value = true
  integratedTrashError.value = ''
  managedError.value = ''
  try {
    const [local, managed] = await Promise.allSettled([
      caps.value.localDeletionHistory ? listDeletionHistory(user, drive) : [],
      caps.value.managedTrash ? listManagedTrash(user, drive) : [],
    ])
    if (generation !== trashGeneration) return
    const bind = rows => (rows || []).map(item => ({ ...item, user, drive }))
    integratedTrashRecords.value = bind(local.value).sort((a, b) => b.deletedAt - a.deletedAt)
    managedRecords.value = bind(managed.value)
    if (local.status === 'rejected') integratedTrashError.value = '读取本地删除记录失败，请刷新重试'
    if (managed.status === 'rejected') managedError.value = '读取 Mnemo 回收站失败，请刷新重试。' + String(managed.reason)
  } finally {
    if (generation === trashGeneration) integratedTrashBusy.value = false
  }
}

function requestTrash(ids) {
  if (!ids.length || !caps.value.recycleBin || mode.value === 'trash') return
  const choice = { ids: [...ids], user: uid.value, drive: did.value, view: currentViewKey() }
  if (!caps.value.managedTrash) return submitTrash(choice, false)
  trashChoice.value = choice
  modal.value = 'trash-choice'
}

async function submitTrash(choice, managed) {
  if (!choice || choice.view !== currentViewKey() || choice.user !== uid.value || choice.drive !== did.value) return
  const { ids, user, drive } = choice
  if (modal.value === 'trash-choice') modal.value = null
  trashChoice.value = null
  const success = await run(() => managed ? changeManagedTrash(user, drive, 'put', ids) : trash(user, drive, ids),
    managed ? '已移入 Mnemo 回收站' : '已移入回收站', { removeIds: ids, extraModes: ['trash'] })
  if (!success && choice.view === currentViewKey()) await refresh()
}

async function actOnManaged(record, action) {
  if (record.user !== uid.value || record.drive !== did.value || integratedTrashBusy.value || mode.value !== 'trash') return
  const generation = trashGeneration
  integratedTrashBusy.value = true
  restoreError.value = ''
  try {
    await changeManagedTrash(record.user, record.drive, action, [record.fileId])
    if (generation !== trashGeneration) return
    if (action === 'restore') forgetRemoved(record.user, record.drive, [record.fileId])
    const dirs = new Set([record.parentId, record.binId, rootKey.value, dirId.value])
    await Promise.all([...dirs].map(id => invalidateDirCache(record.user, record.drive, 'list', id)))
    if (generation === trashGeneration) emit('toast', action === 'restore' ? '已核实文件在原目录' : '已移入网盘原生回收站', 'success')
  } catch (failure) {
    if (generation === trashGeneration) restoreError.value = '「' + record.name + '」' + String(failure)
  } finally {
    if (generation === trashGeneration) {
      integratedTrashBusy.value = false
      await loadIntegratedTrash()
    }
  }
}

function discardManaged(record) {
  askConfirm('将「' + record.name + '」移入网盘原生回收站后，Mnemo 不再保留原地还原入口。文件到期可能被网盘自动清理。', () => actOnManaged(record, 'native'), { danger: true, title: '移入网盘原生回收站', okText: '确认移入' })
}

async function restoreIntegratedTrashRecord(record) {
  if (!record || record.user !== uid.value || record.drive !== did.value || integratedTrashBusy.value) return
  const generation = trashGeneration
  integratedTrashBusy.value = true
  restoreError.value = ''
  try {
    await restoreDeletionHistory(record.user, record.drive, record.fileId)
    if (generation !== trashGeneration) return
    forgetRemoved(record.user, record.drive, [record.fileId])
    emit('toast', `已恢复「${record.name}」`, 'success')
    await invalidateDirCache(record.user, record.drive, 'list', dirId.value)
  } catch (failure) {
    if (generation === trashGeneration) restoreError.value = `还原「${record.name}」失败：${String(failure)}`
  } finally {
    if (generation === trashGeneration) {
      integratedTrashBusy.value = false
      await loadIntegratedTrash()
    }
  }
}

async function checkRecentDeletes() {
  if (integratedTrashBusy.value) return
  const generation = trashGeneration
  integratedTrashBusy.value = true
  restoreError.value = ''
  try {
    const count = await checkCloudDeletions(uid.value, did.value)
    if (generation !== trashGeneration) return
    emit('toast', count ? '已核实 ' + count + ' 项云端删除' : '本次未发现新的可还原项目。完整列表请查看官网。', 'info')
  } catch (failure) {
    if (generation === trashGeneration) restoreError.value = '核对云端删除失败。' + String(failure)
  } finally {
    if (generation === trashGeneration) {
      integratedTrashBusy.value = false
      await loadIntegratedTrash()
    }
  }
}

async function loadEnterpriseTrashPreview() {
  if (!uid.value || !did.value || integratedTrashBusy.value) return
  const generation = trashGeneration
  integratedTrashBusy.value = true
  integratedTrashError.value = ''
  try {
    const snapshot = await previewEnterpriseTrash(uid.value, did.value)
    if (generation === trashGeneration) enterpriseTrashSnapshot.value = snapshot
  } catch (failure) {
    if (generation === trashGeneration) integratedTrashError.value = `读取企业一级回收站失败：${String(failure)}`
  } finally {
    if (generation === trashGeneration) integratedTrashBusy.value = false
  }
}

function confirmClearIntegratedTrash() {
  const generation = trashGeneration
  askConfirm('此操作会清除本机记录的网盘原生删除历史，可能失去原生还原入口。Mnemo 回收站中的待还原项目和网盘文件仍会保留。确定清除？', async () => {
    if (generation !== trashGeneration || integratedTrashBusy.value) return
    integratedTrashBusy.value = true
    try {
      await clearDeletionHistory(uid.value, did.value)
      if (generation !== trashGeneration) return
      integratedTrashRecords.value = []
      restoreError.value = ''
      emit('toast', '已清除本机删除记录', 'success')
    } catch (failure) {
      if (generation === trashGeneration) integratedTrashError.value = String(failure)
    } finally {
      if (generation === trashGeneration) integratedTrashBusy.value = false
    }
  }, { danger: true, title: '清除本机删除记录', okText: '清除记录' })
}
import { getPrefs, setPref } from '../appearance'
import { createNavigationHistory } from '../navigation'
import { directoryCacheKey, recordAccountHealth } from '../workspace'
import { uniqueFileSelection, transferFiles, transferProblem, sameSpace, copyConfirmation } from '../file-transfer'
import { matchShortcut } from '../shortcuts'
import { fileClipboard, clipboardBusy, setFileClipboard, clearFileClipboard, retainClipboardFiles, clipboardPasteSource, rememberClipboardCopy, clipboardMigrationEvent } from '../file-clipboard'
import { recordRecentItem, recentItems, recentEnabled, removeRecentItem } from '../recent-items'

const props = defineProps({
  account: Object,
  dual: Boolean,
  keyboardActive: { type: Boolean, default: true },
  locationKey: { type: String, default: '' },
  cloudDragEnabled: { type: Boolean, default: false },
  cloudDragActive: { type: Boolean, default: false },
  accounts: { type: Array, default: () => [] },
  providers: { type: Array, default: () => [] },
})
const emit = defineEmits(['toast', 'go', 'cloud-drag-start', 'cloud-drag-end', 'cloud-drop'])

// ---------- 状态 ----------
const mode = ref('list') // list | trash | search | favorite
const dirId = ref('root')
const pathStack = ref([]) // [{id,name}]
const files = shallowRef([])
const explicitSelection = shallowRef([])
const selectionRange = shallowRef(null)
const selected = computed({
  get: () => {
    const range = selectionRange.value
    return range ? range.files.slice(range.first, range.last + 1) : explicitSelection.value
  },
  set: files => {
    selectionRange.value = null
    explicitSelection.value = files
  },
})
const selectedCount = computed(() => {
  const range = selectionRange.value
  return range ? range.last - range.first + 1 : explicitSelection.value.length
})
const focusId = ref('')  // 键盘焦点行
const fileOptionPrefix = `pan-file-option-${useId()}`
const selectionAnchorId = ref('')
const loading = ref(false)
const refreshing = ref(false)
const refreshBusy = computed(() => loading.value || refreshing.value)
const error = ref('')
const staleError = ref('')
let pageActive = false
const cloudChanged = ref(false)
let revision, changeTimer, pollGeneration = 0
function stopChangePolling() {
  clearTimeout(changeTimer)
  pollGeneration++
}
function startChangePolling() {
  stopChangePolling()
  if (!pageActive || !caps.value.changeNotice || !uid.value || !did.value) return
  const generation = pollGeneration
  async function poll() {
    let delay = 90000
    try {
      if (!document.hidden) {
        const next = await CloudRevision(uid.value, did.value)
        if (generation !== pollGeneration) return
        if (revision !== undefined && revision !== next) cloudChanged.value = true
        revision = next
      }
    } catch { delay = 600000 }
    if (generation === pollGeneration) changeTimer = setTimeout(poll, delay)
  }
  void poll()
}
const favoriteError = ref('')
const keyword = ref('')       // 全盘搜索关键词
const submittedSearchQuery = ref('')
const searchReturn = ref(null)
const initialPrefs = getPrefs()
const sortKey = ref(['name', 'time', 'size'].includes(initialPrefs.defaultSortKey) ? initialPrefs.defaultSortKey : 'name') // name | time | size
const sortAsc = ref(initialPrefs.defaultSortAsc !== false)
const sortLabel = computed(() => ({ name: '名称', time: '修改时间', size: '大小' }[sortKey.value] + '·' + (sortAsc.value ? '升' : '降')))
const sortMenuItems = computed(() => [
  { header: '排序方式' },
  { icon: sortKey.value === 'name' ? 'check' : '', label: '名称', action: 'key name' },
  { icon: sortKey.value === 'size' ? 'check' : '', label: '大小', action: 'key size' },
  { icon: sortKey.value === 'time' ? 'check' : '', label: '修改时间', action: 'key time' },
  { sep: true },
  { header: '方向' },
  { icon: sortAsc.value ? 'check' : '', label: '升序', action: 'dir asc' },
  { icon: !sortAsc.value ? 'check' : '', label: '降序', action: 'dir desc' },
])
function onSortPick(action) {
  const [kind, v] = action.split(' ')
  if (kind === 'key') sortKey.value = v
  else if (kind === 'dir') sortAsc.value = v === 'asc'
}

// 区间选择模式：开启后点两个行选定区间
const rangIsSelecting = ref(false)
const rangAnchor = ref('')
const viewMode = ref(initialPrefs.viewMode || 'list')  // list | grid | columns
const viewModes = [
  { id: 'list', label: '列表视图', icon: 'list' },
  { id: 'grid', label: '网格视图', icon: 'grid' },
  { id: 'columns', label: '分栏视图', icon: 'browse-columns' },
]
const viewModeIndex = computed(() => Math.max(0, viewModes.findIndex(option => option.id === viewMode.value)))
function setViewMode(nextMode) {
  if (viewMode.value === nextMode) return
  viewMode.value = nextMode
  setPref('viewMode', nextMode)
}
const sideWidth = ref(initialPrefs.sideWidth || 220) // 侧边栏宽度
const DEFAULT_COL_WIDTHS = { size: 108, time: 162 }
const savedColWidths = initialPrefs.listColumnWidths || {}
const colWidths = ref({
  size: Math.max(72, Math.min(220, Number(savedColWidths.size) || DEFAULT_COL_WIDTHS.size)),
  time: Math.max(124, Math.min(280, Number(savedColWidths.time) || DEFAULT_COL_WIDTHS.time)),
})
const listColStyle = computed(() => ({
  '--col-size-width': `${colWidths.value.size}px`,
  '--col-time-width': `${colWidths.value.time}px`,
}))
const resizingCol = ref('')
let colResizeState = null
function colDown(col, e) {
  if (e.button !== 0) return
  e.preventDefault()
  e.stopPropagation()
  resizingCol.value = col
  colResizeState = { col, startX: e.clientX, startSize: colWidths.value.size, startTime: colWidths.value.time }
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
  window.addEventListener('mousemove', colMove)
  window.addEventListener('mouseup', colUp)
}
function colMove(e) {
  if (!colResizeState) return
  const dx = e.clientX - colResizeState.startX
  if (colResizeState.col === 'name-size') {
    // 向左拖增大大小列，向右拖缩小大小列
    colWidths.value = { ...colWidths.value, size: Math.max(72, Math.min(220, Math.round(colResizeState.startSize - dx))) }
  } else if (colResizeState.col === 'size-time') {
    colWidths.value = { ...colWidths.value, time: Math.max(124, Math.min(280, Math.round(colResizeState.startTime - dx))) }
  }
}
function colUp() {
  if (!colResizeState) return
  colResizeState = null
  resizingCol.value = ''
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  window.removeEventListener('mousemove', colMove)
  window.removeEventListener('mouseup', colUp)
  setPref('listColumnWidths', { ...colWidths.value })
}
function resetColWidth(col) {
  if (col === 'name-size') colWidths.value = { ...colWidths.value, size: DEFAULT_COL_WIDTHS.size }
  else if (col === 'size-time') colWidths.value = { ...colWidths.value, time: DEFAULT_COL_WIDTHS.time }
  setPref('listColumnWidths', { ...colWidths.value })
}
const isSideResizing = ref(false)
let sideResizing = null
let sideResizeFrame = 0
let pendingSideWidth = null
function applySideWidth() {
  sideResizeFrame = 0
  if (pendingSideWidth !== null) sideWidth.value = pendingSideWidth
  pendingSideWidth = null
}
function sideDown(e) {
  if (e.button !== 0) return
  e.preventDefault()
  sideResizing = { x: e.clientX, w: sideWidth.value }
  isSideResizing.value = true
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}
function sideMove(e) {
  if (!sideResizing) return
  const w = Math.max(180, Math.min(420, sideResizing.w + (e.clientX - sideResizing.x)))
  pendingSideWidth = w
  if (!sideResizeFrame) sideResizeFrame = requestAnimationFrame(applySideWidth)
}
function sideUp() {
  if (!sideResizing) return
  cancelAnimationFrame(sideResizeFrame)
  applySideWidth()
  sideResizing = null
  isSideResizing.value = false
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  setPref('sideWidth', sideWidth.value)
}
function onSideKey(event) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  if (event.key === 'Home') sideWidth.value = 220
  else if (event.key === 'End') sideWidth.value = 420
  else sideWidth.value = Math.max(180, Math.min(420, sideWidth.value + (event.key === 'ArrowRight' ? 12 : -12)))
  setPref('sideWidth', sideWidth.value)
}
function onTreeNavigation(event) {
  const current = event.target.closest('.tree-node')
  if (!current) return
  const nodes = [...event.currentTarget.querySelectorAll('.tree-node')].filter(node => node.getClientRects().length > 0)
  const index = nodes.indexOf(current)
  if (index < 0 || !nodes.length) return
  if (event.key === 'Enter' || event.key === ' ') {
    event.preventDefault()
    current.click()
    return
  }
  if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
    const arrow = current.querySelector(':scope > .tn-arrow')
    const canToggle = arrow?.querySelector('svg')
    if (canToggle && ((event.key === 'ArrowRight' && !arrow.classList.contains('open')) || (event.key === 'ArrowLeft' && arrow.classList.contains('open')))) {
      event.preventDefault()
      arrow.click()
    } else if (event.key === 'ArrowLeft') {
      const parent = current.closest('.tree-children')?.previousElementSibling
      if (parent?.classList.contains('tree-node')) {
        event.preventDefault()
        parent.focus()
      }
    }
    return
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const nextIndex = event.key === 'Home' ? 0 : event.key === 'End' ? nodes.length - 1 : Math.max(0, Math.min(nodes.length - 1, index + (event.key === 'ArrowDown' ? 1 : -1)))
  nodes[nextIndex]?.focus()
}
const menu = ref(null)
const favorites = ref([])
const favExpanded = ref(false)
const recentExpanded = ref(false)
const accountRecentItems = computed(() => {
  if (!recentEnabled.value || !uid.value) return []
  return recentItems.value.filter(entry => entry.userId === uid.value && entry.driveId === did.value).slice(0, 12)
})
async function openRecentEntry(entry) {
  if (!entry) return
  searchReturn.value = null
  try {
    mode.value = 'list'
    selected.value = []
    keyword.value = ''
    submittedSearchQuery.value = ''
    dirId.value = entry.dirId || rootKey.value
    pathStack.value = Array.isArray(entry.path) ? entry.path.map(part => ({ id: part.id, name: part.name })) : dirId.value === rootKey.value ? [] : [{ id: dirId.value, name: entry.name || '目录' }]
    treeSelected.value = dirId.value
    await load(dirId.value)
    if (error.value) throw new Error(error.value)
    if (!entry.isDir && entry.fileId) {
      const target = files.value.find(item => item.file_id === entry.fileId)
      if (!target) {
        emit('toast', '原文件已移动或删除，已停留在所在目录', 'warn')
        return
      }
      await openFile(target)
    }
  } catch (cause) {
    emit('toast', String(cause?.message || cause), 'warn')
  }
}

// 目录树
const tree = ref({})          // id -> 子目录数组
const treeNames = ref({})     // id -> name
const treeParents = ref({})   // id -> parent id
const expanded = ref({})
const treeSelected = ref('root')
const columnSnapshots = shallowRef({})
const columnErrors = ref({})
let columnLoadSeq = 0

// 弹窗
const modal = ref(null) // mkdir | rename | renamemulti | share | upload | offline | migrate | movedir | copydir | preview | detail | download
const modalBusy = ref(false)
const modalFile = ref(null)
// confirm dialog state: { message, okText, danger, onOk }
const confirmDialog = ref(null)
function askConfirm(message, onOk, opts) {
  confirmDialog.value = { message, onOk, okText: opts?.okText || '确定', danger: opts?.danger || false, title: opts?.title || '确认操作' }
}
function closeConfirm() { confirmDialog.value = null }
function handleConfirmOk() {
  if (!confirmDialog.value) return
  const cb = confirmDialog.value.onOk
  closeConfirm()
  if (typeof cb === 'function') cb()
}
const inputText = ref('')
const shareForm = ref({ name: '', expiration: '', password: '' })
const migrateTarget = ref('') // 目标账号 user_id
const migrateDir = ref('root')
const migrateDirName = ref('根目录')
const migrateDirPick = ref(false)
const migrationPreview = ref(null), migrationChecking = ref(false)
let migrationPreviewSeq = 0
async function checkMigration() {
  if (modal.value !== 'migrate' || !props.account || !migrateTargetAcc.value || !modalFile.value?.length || migrationChecking.value) return
  const target = migrateTargetAcc.value, source = props.account, parent = migrateDir.value
  const seq = ++migrationPreviewSeq
  const ids = modalFile.value.map(file => file.file_id)
  migrationPreview.value = null
  migrationChecking.value = true
  try {
    const result = await PreviewMigration(source.user_id, source.drive_id, target.user_id, target.drive_id, parent, ids)
    if (seq === migrationPreviewSeq) migrationPreview.value = result
  } catch(e) {
    if (seq === migrationPreviewSeq) emit('toast', String(e), 'error')
  } finally {
    if (seq === migrationPreviewSeq) migrationChecking.value = false
  }
}

const uid = computed(() => (props.account ? props.account.user_id : ''))
const did = computed(() => (props.account ? props.account.drive_id : ''))
const cutClipboardIDs = computed(() => {
  const source = fileClipboard.value
  if (!source?.moving || source.account.user_id !== uid.value || source.account.drive_id !== did.value) return new Set()
  return new Set(source.files.map(file => file.file_id))
})
watch(() => props.accounts.map(account => account.user_id + '\0' + account.drive_id), accounts => {
  const source = fileClipboard.value?.account
  if (source && !accounts.includes(source.user_id + '\0' + source.drive_id)) fileClipboard.value = null
})
const caps = computed(() => capsOf(props.account, props.providers))
const searchNotice = computed(() => props.account?.capability_states?.search?.reason || '')
const uploadConflictPolicies = computed(() => Array.isArray(caps.value.uploadConflictPolicies) ? caps.value.uploadConflictPolicies : ['overwrite', 'rename', 'skip'])
const meta = computed(() => providerMetaOf(props.account, props.providers))
const defaultShareExpirationOptions = [
  { value: '', label: '永久有效' },
  { value: '1', label: '1 天' },
  { value: '7', label: '7 天' },
  { value: '30', label: '30 天' },
]
const shareExpirationOptions = computed(() => {
  const values = Array.isArray(caps.value.shareExpirationOptions)
    ? caps.value.shareExpirationOptions.map((v) => Number(v)).filter((v) => Number.isFinite(v) && v >= 0)
    : []
  if (!values.length) return defaultShareExpirationOptions
  return values.map((days) => days === 0
    ? { value: '', label: '永久有效' }
    : { value: String(days), label: days === 365 ? '1 年' : `${days} 天` })
})
function defaultShareExpiration() {
  return shareExpirationOptions.value[0]?.value ?? ''
}
function canReceiveMigration(account) {
  const targetCaps = capsOf(account, props.providers)
  return !!(targetCaps.upload || (Array.isArray(targetCaps.rapidUploadHashes) && targetCaps.rapidUploadHashes.length))
}
const migrateAccounts = computed(() => props.accounts.filter((a) => a.user_id !== uid.value && canReceiveMigration(a)))
const canMigrate = computed(() => !!caps.value.download && migrateAccounts.value.length > 0)

const rootKey = computed(() => meta.value.rootKey || 'root')
const rootTitle = computed(() => meta.value.rootTitle || '全部文件')

// ---------- 数据加载 ----------
// 目录缓存：按 provider、账号、存储、模式、目录和关键词隔离；采用真实 LRU + 文件总条数上限控制内存。
const dirCache = new Map() // key -> { files: File[], at: number }
const DIR_CACHE_MAX = 150
const DIR_CACHE_MAX_FILES = 30000
const DIR_CACHE_TTL_MS = 10 * 60 * 1000
let dirCacheFileCount = 0
const TREE_PREFETCH_LIMIT = 6
const TREE_PREFETCH_CONCURRENCY = 2
const TREE_PREFETCH_DELAY_MS = 180
const directoryRequests = new Map()
let prefetchTimer = null, prefetchQueue = [], prefetchReady = false
const prefetchTasks = new Set()
let viewDisposed = false
const cacheWrites = new Map()
function cacheKeyPart(value) { return encodeURIComponent(String(value ?? '')) }
function validDirectory(list) {
  if (!Array.isArray(list)) return false
  const ids = new Set()
  return list.every(file => {
    const id = file?.file_id
    if (typeof id !== 'string' || !id.trim() || ids.has(id)) return false
    ids.add(id)
    return true
  })
}
function reuseDirectorySnapshot(previous, incoming) {
  if (previous === incoming || !previous.length || !incoming.length) return incoming
  let changed = previous.length !== incoming.length
  let previousById
  const reconciled = incoming.map((file, index) => {
    const atIndex = previous[index]
    let oldFile = atIndex
    if (file.file_id !== atIndex?.file_id) {
      changed = true
      previousById ??= new Map(previous.map(entry => [entry.file_id, entry]))
      oldFile = previousById.get(file.file_id)
    }
    if (file === oldFile) return oldFile
    if (oldFile) {
      const keys = Object.keys(file)
      if (keys.length === Object.keys(oldFile).length && keys.every(key => Object.hasOwn(oldFile, key) && Object.is(file[key], oldFile[key]))) return oldFile
    }
    changed = true
    return file
  })
  return changed ? reconciled : previous
}
function dirCacheKey(uidV, didV, modeV, idV, kwV) {
  return directoryCacheKey(uidV, didV, modeV, idV, kwV)
}
function deleteDirCacheEntry(key) {
  const prev = dirCache.get(key)
  if (!prev) return
  dirCacheFileCount = Math.max(0, dirCacheFileCount - (prev.files?.length || 0))
  dirCache.delete(key)
}
function cacheDir(key, list) {
  deleteDirCacheEntry(key)
  const arr = Array.isArray(list) ? list : []
  dirCache.set(key, { files: arr, at: Date.now() })
  dirCacheFileCount += arr.length
  while (dirCache.size > DIR_CACHE_MAX || (dirCache.size > 1 && dirCacheFileCount > DIR_CACHE_MAX_FILES)) {
    const oldest = dirCache.keys().next().value
    if (oldest === undefined) break
    deleteDirCacheEntry(oldest)
  }
}
function getCachedDir(key) {
  const cached = dirCache.get(key)
  if (!cached) return null
  if (Date.now() - cached.at > DIR_CACHE_TTL_MS) {
    deleteDirCacheEntry(key)
    return null
  }
  // LRU: 命中时移动到 Map 末尾
  dirCache.delete(key)
  dirCache.set(key, cached)
  return cached
}
function queueCacheWrite(key, action) {
  const previous = cacheWrites.get(key) || Promise.resolve()
  const next = previous.catch(() => {}).then(action)
  cacheWrites.set(key, next)
  next.finally(() => {
    if (cacheWrites.get(key) === next) cacheWrites.delete(key)
  }).catch(() => {})
  return next
}
function persistDir(key, list, epoch = cacheEpoch) {
  return queueCacheWrite(key, () => {
    if (epoch !== cacheEpoch) return
    return SaveDirectoryCache(key, list || [])
  })
}
function isPersistableMode(modeV) { return modeV === 'list' }
// 写操作短时墓碑：覆盖云盘最终一致性窗口（删完立刻拉列表偶现刚删文件），避免用户必须手动刷新。
const recentDeleted = new Map() // 仅在原视图内暂时隐藏已移除的文件
let postMutateRecheckTimer = null
function tombstoneKey(user, drive, fileId) { return `${user}\0${drive}\0${fileId}` }
const REMOVE_GRACE_MS = 4000
function forgetRemoved(user, drive, ids) {
  for (const id of ids) recentDeleted.delete(tombstoneKey(user, drive, id))
}
function recordDeletedTombstones(user, drive, ids, origin) {
  const expires = Date.now() + REMOVE_GRACE_MS
  for (const id of ids) recentDeleted.set(tombstoneKey(user, drive, id), { origin, expires })
}
function filterTombstones(user, drive, list, origin) {
  if (!recentDeleted.size || !Array.isArray(list)) return { filtered: list, hadStale: false }
  const now = Date.now()
  for (const [key, mark] of recentDeleted) if (mark.expires <= now) recentDeleted.delete(key)
  let hadStale = false
  const filtered = list.filter(item => {
    const stale = recentDeleted.get(tombstoneKey(user, drive, item?.file_id))?.origin === origin
    if (stale) hadStale = true
    return !stale
  })
  return { filtered, hadStale }
}
function applyOptimisticRemove(ids) {
  if (!ids?.length) return
  const drop = new Set(ids)
  const nextFiles = files.value.filter(file => !drop.has(file.file_id))
  if (nextFiles.length !== files.value.length) files.value = nextFiles
  const nextSelected = selected.value.filter(file => !drop.has(file.file_id))
  if (nextSelected.length !== selected.value.length) selected.value = nextSelected
  if (mode.value === 'list' && tree.value[dirId.value]) {
    tree.value[dirId.value] = tree.value[dirId.value].filter(node => !drop.has(node.file_id))
  }
}

async function invalidateDirCache(uidV, didV, modeV, idV, extraModes = []) {
  if (uidV === uid.value && didV === did.value && modeV === 'list') {
    const snapshots = { ...columnSnapshots.value }
    delete snapshots[idV]
    columnSnapshots.value = snapshots
  }
  if (uidV === uid.value && didV === did.value && modeV === mode.value && idV === dirId.value) {
    cacheEpoch++
    cancelDirectoryPrefetch()
  }
  // 变更后同步清掉内存与持久化目录缓存，避免后台刷新前读回旧数据
  const modesToClear = [modeV, ...extraModes]
  const deleteJobs = []
  for (const m of modesToClear) {
    const targetId = m === 'list' ? idV : ''
    const prefix = dirCacheKey(uidV, didV, m, targetId, '')
    for (const k of [...dirCache.keys()]) {
      if (k.startsWith(prefix)) deleteDirCacheEntry(k)
    }
    const key = dirCacheKey(uidV, didV, m, targetId, '')
    deleteJobs.push(queueCacheWrite(key, () => DeleteDirectoryCache(key)).catch(() => {}))
  }
  await Promise.all(deleteJobs)
}
let loadSeq = 0
let cacheEpoch = 0
let displayedContentKey = ''

// ---------- 滚动位置记忆 ----------
// 列表和网格独立记忆滚动位置，搜索词和账号空间也分别记录。
const listEl = ref(null)
const scrollMemory = new Map()
const SCROLL_MEMORY_MAX = 300
let listScrollKey = ''
let restoringListScroll = false
const VIRTUAL_THRESHOLD = 200
const LIST_ROW_PITCH = 48
const VIRTUAL_OVERSCAN = 10
const virtualScrollTop = ref(0)
const virtualViewportHeight = ref(0)
const gridColumnCount = ref(1)
let listResizeFrame = 0
const gridRowPitch = ref(168)
const gridRowGap = ref(8)
let listResizeObserver = null

function currentViewKey() { return dirCacheKey(uid.value, did.value, mode.value, mode.value === 'trash' ? '' : dirId.value, mode.value === 'search' ? submittedSearchQuery.value : '') }
function currentScrollKey() { return `${viewMode.value}:${currentViewKey()}` }

function updateVirtualMetrics(el = listEl.value) {
  if (!el || el !== listEl.value) return
  const oldViewport = virtualViewportHeight.value
  virtualViewportHeight.value = el.clientHeight || 0
  if (!el.classList.contains('gridlist')) return
  const style = getComputedStyle(el)
  const template = style.gridTemplateColumns || ''
  const tracks = template.match(/(?:^|\s)[\d.]+px(?=\s|$)/g)
  const columns = Math.max(1, tracks?.length || Math.floor(Math.max(0, el.clientWidth - 24) / 140) || 1)
  const gap = Number.parseFloat(style.rowGap) || 0
  const pitch = (Number.parseFloat(style.getPropertyValue('--virtual-grid-card-height')) || 160) + gap
  const oldColumns = gridColumnCount.value
  const oldPitch = gridRowPitch.value
  const oldGap = gridRowGap.value
  gridColumnCount.value = columns
  gridRowGap.value = gap
  gridRowPitch.value = pitch
  if (!gridVirtualized.value || restoringListScroll || !oldViewport || !virtualViewportHeight.value || (columns === oldColumns && pitch === oldPitch && gap === oldGap)) return
  const top = virtualScrollTop.value
  if (!top) return
  const paddingTop = Number.parseFloat(style.paddingTop) || 0
  const padding = paddingTop + (Number.parseFloat(style.paddingBottom) || 0)
  const total = listShown.value.length
  const oldMax = Math.ceil(total / oldColumns) * oldPitch - oldGap + padding - oldViewport
  const newMax = Math.max(0, Math.ceil(total / columns) * pitch - gap + padding - virtualViewportHeight.value)
  const oldRow = Math.max(0, Math.floor((top - paddingTop + oldGap) / oldPitch))
  const index = Math.min(total - 1, oldRow * oldColumns)
  const offset = top - paddingTop - oldRow * oldPitch
  const target = oldMax > 0 && top >= oldMax - 1 ? newMax
    : Math.min(newMax, Math.max(0, paddingTop + Math.floor(index / columns) * pitch + Math.min(offset, pitch - gap - 1)))
  restoringListScroll = true
  virtualScrollTop.value = target
  nextTick(() => {
    if (el !== listEl.value) return
    el.scrollTop = target
    restoringListScroll = false
    onListScroll()
  })
}

function onListScroll(e) {
  const el = e?.currentTarget || listEl.value
  if (!el || el !== listEl.value || restoringListScroll || !listScrollKey) return
  const top = el.scrollTop
  if (virtualScrollTop.value !== top) virtualScrollTop.value = top
  const key = listScrollKey
  // 切换视图前同步保存位置，避免切换后丢失最后一次滚动。
  scrollMemory.set(key, top)
  if (scrollMemory.size > SCROLL_MEMORY_MAX) scrollMemory.delete(scrollMemory.keys().next().value)
}

async function load(id, options = {}) {
  if (!props.account) return
  cancelDirectoryPrefetch()
  const seq = ++loadSeq
  const epoch = cacheEpoch
  const snapUid = uid.value, snapDid = did.value, snapMode = mode.value
  const snapKw = snapMode === 'search' ? submittedSearchQuery.value : ''
  const ckey = dirCacheKey(snapUid, snapDid, snapMode, snapMode === 'trash' ? '' : id, snapKw)
  if (displayedContentKey !== ckey) {
    selected.value = []
    focusId.value = ''
    selectionAnchorId.value = ''
  }
  // 快路径：有缓存先立即展示，后台静默刷新
  const cached = getCachedDir(ckey)
  let displayedCache = Boolean(cached)
  let networkDone = false
  if (cached) {
    files.value = cached.files
    displayedContentKey = ckey
    loading.value = false
    if (snapMode === 'list') updateTreeSnapshot(id, cached.files, snapUid, snapDid)
  }
  else {
    if (displayedContentKey !== ckey) {
      files.value = []
      displayedContentKey = ckey
    }
    loading.value = true
  }
  error.value = ''
  staleError.value = ''
  if (!cached && isPersistableMode(snapMode)) {
    // Persistent cache is a second fast path for a newly mounted page. It is
    // intentionally account/provider keyed and is ignored once fresh data
    // has arrived from the provider.
    GetDirectoryCache(ckey).then((list) => {
      if (seq !== loadSeq || epoch !== cacheEpoch || snapMode !== mode.value || networkDone || !validDirectory(list)) return
      displayedCache = true
      files.value = list
      displayedContentKey = ckey
      cacheDir(ckey, list)
      if (snapMode === 'list') updateTreeSnapshot(id, list, snapUid, snapDid)
      loading.value = false
    }).catch(() => {})
  }
  try {
    let list
    if (snapMode === 'trash') list = (await listTrash(snapUid, snapDid)) || []
    else if (snapMode === 'search') list = snapKw ? (await search(snapUid, snapDid, snapKw)) || [] : []
    else list = await requestDirectory(snapUid, snapDid, id, epoch, options)
    networkDone = true
    // 时序保护：过期响应（账号/目录已切换或有更新请求）直接丢弃
    if (seq !== loadSeq || epoch !== cacheEpoch || snapMode !== mode.value || snapUid !== uid.value || snapDid !== did.value) return
    recordAccountHealth(snapUid)
    if (snapMode !== 'list' && !validDirectory(list)) throw new Error('目录数据异常，请刷新重试')
    const { filtered: cleanList, hadStale } = filterTombstones(snapUid, snapDid, list, ckey)
    list = cleanList
    if (displayedContentKey === ckey) list = reuseDirectorySnapshot(files.value, list)
    files.value = list
    displayedContentKey = ckey
    cacheDir(ckey, list)
    if (epoch === cacheEpoch && isPersistableMode(snapMode)) persistDir(ckey, list, epoch).catch(() => {})
    if (snapMode === 'list') {
      cloudChanged.value = false
      updateTreeSnapshot(id, list, snapUid, snapDid)
      scheduleDirectoryPrefetch(list)
    }
    if (hadStale && !options.isRecheck) {
      clearTimeout(postMutateRecheckTimer)
      postMutateRecheckTimer = setTimeout(() => {
        if (!viewDisposed && ckey === currentViewKey()) {
          void load(id, { silent: true, isRecheck: true })
        }
      }, REMOVE_GRACE_MS + 50)
    }
  } catch (e) {
    networkDone = true
    if (seq !== loadSeq || epoch !== cacheEpoch || snapMode !== mode.value || snapUid !== uid.value || snapDid !== did.value) return
    recordAccountHealth(snapUid, e)
    if (!displayedCache) {
      error.value = String(e)
      files.value = []
    } else staleError.value = String(e)
  }
  if (seq === loadSeq) loading.value = false
}

function updateTreeSnapshot(id, list, snapUid = uid.value, snapDid = did.value) {
  if (snapUid !== uid.value || snapDid !== did.value) return
  if (tree.value[id] && columnSnapshots.value[id] === list) return
  tree.value[id] = sortedDirectories(list || [])
  const snapshots = { ...columnSnapshots.value, [id]: list }
  columnSnapshots.value = Object.fromEntries(Object.entries(snapshots).slice(-DIR_CACHE_MAX))
  for (const f of tree.value[id]) {
    treeNames.value[f.file_id] = f.name
    treeParents.value[f.file_id] = id
  }
}

const STARTUP_DIRECTORY_RETRY_DELAY_MS = 1000

function requestDirectory(user, drive, id, epoch = cacheEpoch, options = {}) {
  const prefetchTask = options.prefetchTask
  const silent = options.silent === true
  // 静默启动读取与用户手动读取不共享失败请求：后者必须继续走统一错误提示。
  const channel = prefetchTask ? 'prefetch' : silent ? 'silent' : 'interactive'
  const key = `${channel}|${epoch}|${dirCacheKey(user, drive, 'list', id, '')}`
  if (directoryRequests.has(key)) return directoryRequests.get(key)
  const request = silent ? listDirSilently : listDir
  const pending = Promise.resolve().then(async () => {
    if (prefetchTask?.cancelled) return []
    // 某些网盘在应用刚启动时仍在刷新令牌。仅自动读取短暂重试一次，既避免
    // 误报，也不会把真实的长期故障隐藏成无限请求。
    for (let attempt = 0; ; attempt++) {
      try {
        const result = await request(user, drive, id)
        const list = result || []
        if (!validDirectory(list)) throw new Error('目录数据异常，请刷新重试')
        return list
      } catch (cause) {
        if (prefetchTask || !silent || attempt > 0 || epoch !== cacheEpoch || user !== uid.value || drive !== did.value) throw cause
        await new Promise(resolve => setTimeout(resolve, STARTUP_DIRECTORY_RETRY_DELAY_MS))
      }
    }
  })
  directoryRequests.set(key, pending)
  pending.finally(() => { if (directoryRequests.get(key) === pending) directoryRequests.delete(key) }).catch(() => {})
  return pending
}

function cancelDirectoryPrefetch() {
  clearTimeout(prefetchTimer)
  prefetchQueue = []
  prefetchReady = false
  for (const task of prefetchTasks) {
    task.cancelled = true
    if (!task.requested) prefetchTasks.delete(task)
  }
}

function scheduleDirectoryPrefetch(list) {
  if (!pageActive || viewDisposed || mode.value !== 'list') return
  cancelDirectoryPrefetch()
  const seen = new Set()
  const queue = []
  for (const file of list) {
    if (!file.isDir || !file.file_id || seen.has(file.file_id)) continue
    seen.add(file.file_id)
    if (getCachedDir(dirCacheKey(uid.value, did.value, 'list', file.file_id, ''))) continue
    queue.push({ id: file.file_id, user: uid.value, drive: did.value, epoch: cacheEpoch })
    if (queue.length === TREE_PREFETCH_LIMIT) break
  }
  prefetchQueue = queue
  if (!queue.length) return
  prefetchTimer = setTimeout(() => { prefetchReady = true; drainDirectoryPrefetch() }, TREE_PREFETCH_DELAY_MS)
}

function drainDirectoryPrefetch() {
  if (!prefetchReady || !pageActive || viewDisposed) return
  while (prefetchTasks.size < TREE_PREFETCH_CONCURRENCY && prefetchQueue.length) {
    const item = prefetchQueue.shift()
    if (item.user !== uid.value || item.drive !== did.value || item.epoch !== cacheEpoch) continue
    const task = { cancelled: false, requested: false }
    prefetchTasks.add(task)
    listDirectorySnapshot(item.id, { silent: true, prefetchTask: task }).catch(() => {}).finally(() => {
      prefetchTasks.delete(task)
      drainDirectoryPrefetch()
    })
  }
}

async function listDirectorySnapshot(id, options = {}) {
  const snapUid = uid.value, snapDid = did.value
  const epoch = cacheEpoch
  const { prefetchTask } = options
  const obsolete = () => prefetchTask?.cancelled || epoch !== cacheEpoch || snapUid !== uid.value || snapDid !== did.value
  const key = dirCacheKey(snapUid, snapDid, 'list', id, '')
  const inMemory = getCachedDir(key)
  if (inMemory) {
    if (!options.previewOnly) updateTreeSnapshot(id, inMemory.files, snapUid, snapDid)
    return inMemory.files
  }
  const persisted = await GetDirectoryCache(key).catch(() => null)
  if (obsolete()) return []
  if (validDirectory(persisted)) {
    cacheDir(key, persisted)
    if (!options.previewOnly) updateTreeSnapshot(id, persisted, snapUid, snapDid)
    return persisted
  }
  if (prefetchTask) prefetchTask.requested = true
  const list = await requestDirectory(snapUid, snapDid, id, epoch, options)
  if (obsolete()) return []
  cacheDir(key, list)
  if (!options.previewOnly) {
    persistDir(key, list, epoch).catch(() => {})
    updateTreeSnapshot(id, list, snapUid, snapDid)
  }
  return list
}

let favoriteLoadSeq = 0
const favoritesLoaded = ref(false)
async function loadFavorites() {
  const seq = ++favoriteLoadSeq
  if (!props.account) { favorites.value = []; favoriteError.value = ''; return }
  const snapUid = uid.value, snapDid = did.value
  try {
    const list = (await ListFavorites(snapUid, snapDid)) || []
    if (!viewDisposed && seq === favoriteLoadSeq && snapUid === uid.value && snapDid === did.value) {
      favorites.value = list
      favoritesLoaded.value = true
      favoriteError.value = ''
    }
  } catch (e) {
    if (!viewDisposed && seq === favoriteLoadSeq && snapUid === uid.value && snapDid === did.value) favoriteError.value = String(e && e.message ? e.message : e)
  }
}

const displayFiles = computed(() => {
  const arr = [...files.value]
  const key = sortKey.value
  arr.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    let r = 0
    if (key === 'name') r = compareFileNames(a, b)
    else if (key === 'time') r = (a.time || 0) - (b.time || 0)
    else r = (a.size || 0) - (b.size || 0)
    return (sortAsc.value ? r : -r) || compareFileNames(a, b)
  })
  return arr
})

const statusSummary = computed(() => {
  const list = listShown.value
  let folders = 0, fileCount = 0, totalSize = 0
  for (const item of list) {
    if (item.isDir) folders++
    else { fileCount++; totalSize += Number(item.size) || 0 }
  }
  const range = selectionRange.value
  let selSize = 0
  if (range) {
    for (let i = range.first; i <= range.last; i++) {
      const item = range.files[i]
      if (item && !item.isDir) selSize += Number(item.size) || 0
    }
  } else {
    for (const item of explicitSelection.value) {
      if (!item.isDir) selSize += Number(item.size) || 0
    }
  }
  return {
    total: list.length,
    rawTotal: mode.value === 'favorite' ? favoriteFiles.value.length : files.value.length,
    folders,
    fileCount,
    totalSize,
    totalSizeText: totalSize > 0 ? formatBytes(totalSize) : '',
    selCount: selectedCount.value,
    selSize,
    selSizeText: selSize > 0 ? formatBytes(selSize) : '',
  }
})

const allSelectedFav = computed(() => {
  if (!selectedCount.value) return false
  const range = selectionRange.value
  if (range) {
    for (let i = range.first; i <= range.last; i++) {
      if (!isFav(range.files[i])) return false
    }
    return true
  }
  return explicitSelection.value.every(isFav)
})

function copyCurrentPath() {
  const pathText = crumbs.value.map(c => c.name).join(' / ')
  copyText(pathText).then(() => emit('toast', '当前路径已复制', 'success')).catch(() => {})
}

// 名称高亮：搜索关键词命中部分拆段（模板用 <mark> 渲染，无关键词时零开销）
const hlKeyword = computed(() => (mode.value === 'search' ? submittedSearchQuery.value : ''))
// 使用非响应式 Set，单张缩略图失败仅更新自身组件状态，彻底消除视口内 O(N²) 级联重算。
const thumbErrors = new Set()
function markThumbError(source) {
  thumbErrors.add(source)
  if (thumbErrors.size > 512) thumbErrors.delete(thumbErrors.values().next().value)
}

function namePartsOf(name, kw) {
  if (!kw) return null
  const str = String(name || '')
  const i = str.toLowerCase().indexOf(kw.toLowerCase())
  if (i < 0) return null
  return [
    { text: str.slice(0, i), hit: false },
    { text: str.slice(i, i + kw.length), hit: true },
    { text: str.slice(i + kw.length), hit: false },
  ]
}

// 只格式化视口内的文件；大目录的其余文件不参与每次行模型计算。
function renderRows(files, { start, end }, previous) {
  const kw = hlKeyword.value
  const reusable = previous?.keyword === kw ? previous : null
  let previousByFile
  const rows = new Array(end - start)
  for (let index = start; index < end; index++) {
    const file = files[index]
    let cached = reusable?.rows[index - reusable.start]
    if (cached?.f !== file && reusable && reusable.files !== files) {
      previousByFile ??= new Map(reusable.rows.map(row => [row.f, row]))
      cached = previousByFile.get(file)
    }
    rows[index - start] = cached?.f === file ? cached : {
      f: file,
      icon: iconOf(file),
      parts: kw ? namePartsOf(file.name, kw) : null,
      sizeText: file.isDir ? (file.file_count != null ? file.file_count + ' 项' : '-') : formatBytes(file.size),
      timeParts: formatTimeParts(file.time),
    }
  }
  return { start, keyword: kw, files, rows }
}

const crumbs = computed(() => [{ id: rootKey.value, name: rootTitle.value }, ...pathStack.value])
const emptyColumnFiles = []
const sortedColumnSnapshots = new WeakMap()
function sortedColumnFiles(snapshot) {
  if (!snapshot) return emptyColumnFiles
  let sorted = sortedColumnSnapshots.get(snapshot)
  if (!sorted) {
    sorted = [...snapshot].sort((left, right) => Number(right.isDir) - Number(left.isDir) || compareFileNames(left, right))
    sortedColumnSnapshots.set(snapshot, sorted)
  }
  return sorted
}
const browserColumns = computed(previous => {
  if (mode.value !== 'list') return [{ id: mode.value, name: modeTitle.value, files: listShown.value }]
  const next = crumbs.value.map((crumb, index) => ({ ...crumb,
    files: index === crumbs.value.length - 1 ? listShown.value : sortedColumnFiles(columnSnapshots.value[crumb.id]),
    activeId: crumbs.value[index + 1]?.id || '',
    loading: index < crumbs.value.length - 1 && !columnSnapshots.value[crumb.id] && !columnErrors.value[crumb.id],
    error: columnErrors.value[crumb.id] || '',
  }))
  if (searchReturn.value?.partial) next.shift()
  return next.map((column, index) => {
    const cached = previous?.[index]
    return cached?.id === column.id && cached.name === column.name && cached.files === column.files && cached.activeId === column.activeId && cached.loading === column.loading && cached.error === column.error ? cached : column
  })
})
async function loadColumnAncestors() {
  const seq = ++columnLoadSeq
  if (viewMode.value !== 'columns' || mode.value !== 'list') return
  const account = uid.value, drive = did.value
  const ancestors = crumbs.value.slice(searchReturn.value?.partial ? 1 : 0, -1)
  for (const ancestor of ancestors) {
    if (seq !== columnLoadSeq || account !== uid.value || drive !== did.value) return
    if (columnSnapshots.value[ancestor.id]) continue
    try { await listDirectorySnapshot(ancestor.id) }
    catch (cause) {
      if (seq === columnLoadSeq && account === uid.value && drive === did.value) columnErrors.value = { ...columnErrors.value, [ancestor.id]: String(cause?.message || cause) }
    }
  }
}
watch([viewMode, () => JSON.stringify(pathStack.value), mode], loadColumnAncestors, { flush: 'post' })
async function retryColumn(id) {
  columnErrors.value = { ...columnErrors.value, [id]: '' }
  await loadColumnAncestors()
}
async function selectColumnFile(index, file, event, open = false, navigate = true) {
  if (mode.value === 'list' && searchReturn.value?.partial) index++
  const ancestor = mode.value === 'list' && index < crumbs.value.length - 1
  if (ancestor) {
    if (index === 0) searchReturn.value = null
    const parent = crumbs.value[index]
    pathStack.value = pathStack.value.slice(0, index)
    dirId.value = parent.id
    treeSelected.value = parent.id
    clearSelection()
    const user = uid.value, drive = did.value
    const pending = load(parent.id), seq = loadSeq
    await pending
    if (seq !== loadSeq || user !== uid.value || drive !== did.value || dirId.value !== parent.id || mode.value !== 'list' || error.value) return
    file = files.value.find(entry => entry.file_id === file.file_id)
    if (!file) return
  }
  toggleSel(file, event)
  if (open || (navigate && file.isDir && !event?.ctrlKey && !event?.metaKey && !event?.shiftKey)) onRowOpen(file)
}
async function contextColumnFile(index, event, file) {
  const user = uid.value, drive = did.value
  if (index < browserColumns.value.length - 1) await selectColumnFile(index, file, event, false, false)
  if (user === uid.value && drive === did.value && fileIndexes.value.has(file.file_id)) onCtx(event, file)
}

const modeTitle = computed(() => ({
  trash: '回收站',
  favorite: '收藏',
  search: submittedSearchQuery.value ? `搜索“${submittedSearchQuery.value}”` : '搜索',
}[mode.value] || ''))

// ---------- 导航 ----------
function returnToSearch() {
  const origin = searchReturn.value
  if (!origin) return
  searchReturn.value = null
  dirId.value = origin.dirId
  pathStack.value = origin.path
  keyword.value = submittedSearchQuery.value = origin.query
  mode.value = 'search'
  treeSelected.value = ''
  clearSelection()
  load(dirId.value)
}
function openDir(file) {
  if (mode.value === 'search') {
    const chain = []
    const seen = new Set([file.file_id])
    let parent = file.parent_file_id || treeParents.value[file.file_id]
    while (parent && parent !== rootKey.value && !seen.has(parent)) {
      seen.add(parent)
      chain.unshift({ id: parent, name: treeNames.value[parent] || '所在目录' })
      parent = treeParents.value[parent]
    }
    searchReturn.value = { dirId: dirId.value, path: [...pathStack.value], query: submittedSearchQuery.value, partial: parent !== rootKey.value }
    pathStack.value = chain
  }
  pathStack.value.push({ id: file.file_id, name: file.name })
  dirId.value = file.file_id
  treeSelected.value = file.file_id
  mode.value = 'list'
  selected.value = []
  load(file.file_id).then(() => {
    if (!error.value && !searchReturn.value?.partial && uid.value === props.account?.user_id && dirId.value === file.file_id) {
      recordRecentItem({ userId: uid.value, driveId: did.value, fileId: file.file_id, dirId: file.file_id, name: file.name, isDir: true, path: pathStack.value })
    }
  })
}

function goCrumb(i) {
  if (i === 0 && searchReturn.value?.partial) return returnToSearch()
  if (i === crumbs.value.length - 1) return
  pathStack.value = pathStack.value.slice(0, i)
  dirId.value = crumbs.value[i].id
  treeSelected.value = dirId.value
  mode.value = 'list'
  selected.value = []
  load(dirId.value)
}

function goUp() {
  if (pathStack.value.length === 1 && searchReturn.value?.partial) return returnToSearch()
  if (!pathStack.value.length) return
  pathStack.value.pop()
  selected.value = []
  dirId.value = pathStack.value.length ? pathStack.value[pathStack.value.length - 1].id : rootKey.value
  treeSelected.value = dirId.value
  load(dirId.value)
}

function goHome(options = {}) {
  searchReturn.value = null
  mode.value = 'list'
  pathStack.value = []
  dirId.value = rootKey.value
  treeSelected.value = dirId.value
  keyword.value = ''
  submittedSearchQuery.value = ''
  selected.value = []
  load(dirId.value, options)
}

const locationHistory = createNavigationHistory()
let historyAccount = ''
let restoringLocation = false
function locationSnapshot() {
  return { mode: mode.value, dirId: dirId.value, searchReturn: searchReturn.value, path: pathStack.value, keyword: mode.value === 'search' ? submittedSearchQuery.value : '', selected: treeSelected.value }
}
watch([uid, did, rootKey, mode, dirId, () => JSON.stringify(pathStack.value), submittedSearchQuery], () => {
  const account = JSON.stringify([uid.value, did.value, rootKey.value])
  if (account !== historyAccount) {
    historyAccount = account
    locationHistory.reset(locationSnapshot())
  } else if (!restoringLocation && (mode.value !== 'search' || submittedSearchQuery.value)) locationHistory.record(locationSnapshot())
}, { flush: 'post', immediate: true })
function navigateHistory(direction) {
  if (!props.account || restoringLocation) return false
  const destination = locationHistory.move(direction)
  if (!destination) return false
  restoringLocation = true
  mode.value = destination.mode
  dirId.value = destination.dirId
  searchReturn.value = destination.searchReturn
  pathStack.value = destination.path
  keyword.value = destination.keyword
  submittedSearchQuery.value = destination.keyword
  treeSelected.value = destination.selected
  selected.value = []
  focusId.value = ''
  menu.value = null
  suppressHoverPreview()
  refresh()
  nextTick(() => { restoringLocation = false })
  return true
}

function refresh() {
  if (mode.value === 'list') return load(dirId.value).then(loadColumnAncestors)
  if (mode.value === 'favorite') return loadFavorites()
  if (mode.value === 'search') return submittedSearchQuery.value ? load(dirId.value) : undefined
  if (mode.value === 'trash' && hasIntegratedTrash.value) return loadIntegratedTrash()
  return load(null)
}

async function refreshFromToolbar() {
  if (refreshBusy.value) return
  refreshing.value = true
  try { await refresh() }
  finally { refreshing.value = false }
}

function showTrash() {
  trashQuery.value = ''
  mode.value = 'trash'
  selected.value = []
  treeSelected.value = 'trash'
  enterpriseTrashSnapshot.value = null
  if (hasIntegratedTrash.value) {
    loadSeq++
    cancelDirectoryPrefetch()
    loading.value = false
    error.value = ''
    staleError.value = ''
    void loadIntegratedTrash()
  } else {
    load()
  }
}

function showFavorites() {
  loadSeq++
  cancelDirectoryPrefetch()
  mode.value = 'favorite'
  loading.value = false
  error.value = ''
  staleError.value = ''
  selected.value = []
  treeSelected.value = 'favorite'
  loadFavorites()
}

function favoriteFile(f) {
  return {
    size: 0, time: f.added, category: '', ...f.file,
    drive_id: f.drive_id, file_id: f.file_id, name: f.name, isDir: f.isDir, starred: true,
  }
}
const favoriteFiles = computed(() => favorites.value.map(favoriteFile))

// 搜索：Enter/按钮触发；Esc 清空并返回目录
function enterSearch() {
  if (!caps.value.search) return
  if (mode.value === 'search') {
    nextTick(() => document.getElementById('pan-search-' + props.locationKey)?.focus())
    return
  }
  loadSeq++
  cancelDirectoryPrefetch()
  mode.value = 'search'
  keyword.value = ''
  submittedSearchQuery.value = ''
  loading.value = false
  error.value = ''
  staleError.value = ''
  selected.value = []
  treeSelected.value = ''
  files.value = []
  nextTick(() => document.getElementById('pan-search-' + props.locationKey)?.focus())
}
function goSearch(event) {
  const query = keyword.value.trim()
  if (event?.isComposing || event?.keyCode === 229 || !query) return
  mode.value = 'search'
  submittedSearchQuery.value = query
  selected.value = []
  treeSelected.value = ''
  load(dirId.value)
}
const searchButton = ref(null)
function exitToolbarSearch() {
  keyword.value = ''
  submittedSearchQuery.value = ''
  if (mode.value === 'search') {
    mode.value = 'list'
    treeSelected.value = dirId.value
    clearSelection()
    load(dirId.value)
  }
  nextTick(() => searchButton.value?.focus({ preventScroll: true }))
}
function onSearchKey(event) {
  if (event.isComposing || event.keyCode === 229 || !['Enter', 'Escape'].includes(event.key)) return
  event.preventDefault()
  event.stopPropagation()
  if (event.key === 'Enter') goSearch(event)
  else exitToolbarSearch()
}

// ---------- 目录树 ----------
function treeChildren(id) { return tree.value[id] || [] }

// ---------- 位置持久化：切走再切回/重启后恢复到之前的目录 ----------
let locSaveTimer = null
function persistLocation() {
  const a = props.account
  if (!a || mode.value !== 'list' || searchReturn.value?.partial) return
  clearTimeout(locSaveTimer)
  const location = {
    dirId: dirId.value,
    driveId: did.value,
    rootKey: rootKey.value,
    pathStack: [...pathStack.value],
    treeSelected: treeSelected.value,
    expanded: Object.keys(expanded.value).filter((key) => expanded.value[key]),
  }
  locSaveTimer = setTimeout(() => {
    const all = { ...(getPrefs().panLocations || {}) }
    all[a.user_id + props.locationKey] = location
    // 最多保留最近 20 个账号的位置
    const keys = Object.keys(all)
    if (keys.length > 20) for (const k of keys.slice(0, keys.length - 20)) delete all[k]
    setPref('panLocations', all)
  }, 400)
}

watch(() => [dirId.value, treeSelected.value, JSON.stringify(pathStack.value), JSON.stringify(expanded.value)], persistLocation)

async function toggleTree(idOrNode, name) {
  suppressHoverPreview()
  const id = typeof idOrNode === 'object' ? idOrNode.file_id : idOrNode
  expanded.value[id] = !expanded.value[id]
  const snapUid = uid.value, snapDid = did.value
  const epoch = cacheEpoch
  const seq = loadSeq
  if (expanded.value[id] && !tree.value[id] && props.account) {
    try {
      const list = await listDirectorySnapshot(id)
      if (epoch !== cacheEpoch || snapUid !== uid.value || snapDid !== did.value) return
      updateTreeSnapshot(id, list, snapUid, snapDid)
      if (seq === loadSeq && expanded.value[id]) scheduleDirectoryPrefetch(list)
    } catch (e) {
      if (epoch === cacheEpoch && snapUid === uid.value && snapDid === did.value) {
        expanded.value[id] = false
        emit('toast', `目录树加载失败：${String(e && e.message ? e.message : e)}`, 'error')
      }
    }
  }
}

// 幂等展开（加载子目录），用于根节点默认展开
async function expandTree(id, name, options = {}) {
  if (expanded.value[id] && tree.value[id]) return
  expanded.value[id] = true
  const snapUid = uid.value, snapDid = did.value
  const epoch = cacheEpoch
  if (!tree.value[id] && props.account) {
    try {
      const list = await listDirectorySnapshot(id, options)
      if (epoch !== cacheEpoch || snapUid !== uid.value || snapDid !== did.value) return
      updateTreeSnapshot(id, list, snapUid, snapDid)
    } catch (e) {
      if (epoch === cacheEpoch && snapUid === uid.value && snapDid === did.value) {
        expanded.value[id] = false
        if (!options.silent) emit('toast', `目录树加载失败：${String(e && e.message ? e.message : e)}`, 'error')
      }
    }
  }
}

function selectTreeNode(idOrNode, name) {
  searchReturn.value = null
  suppressHoverPreview()
  const id = typeof idOrNode === 'object' ? idOrNode.file_id : idOrNode
  if (typeof idOrNode === 'object') name = idOrNode.name
  treeSelected.value = id
  mode.value = 'list'
  selected.value = []
  if (id === rootKey.value) { pathStack.value = [] }
  else {
    const chain = []
    const seen = new Set()
    let current = id
    while (current && current !== rootKey.value && !seen.has(current)) {
      seen.add(current)
      chain.unshift({ id: current, name: treeNames.value[current] || (current === id ? name : current) })
      current = treeParents.value[current] || ''
    }
    pathStack.value = chain.length ? chain : [{ id, name }]
  }
  dirId.value = id
  load(id)
  // 双击跳转后展开该节点（加载子目录），便于在树中定位
  if (!expanded.value[id]) toggleTree(id, name)
}

// ---------- 选中 ----------
const explicitSelSet = computed(() => new Set(explicitSelection.value.map((s) => s.file_id)))
const selSet = computed(() => {
  const range = selectionRange.value
  if (range) {
    const ids = new Set()
    for (let i = range.first; i <= range.last; i++) ids.add(range.files[i].file_id)
    return ids
  }
  return explicitSelSet.value
})
function isSelIndex(file, index) {
  const range = selectionRange.value
  if (range && range.files === listShown.value) {
    return index >= range.first && index <= range.last
  }
  return explicitSelSet.value.has(file.file_id)
}
function isSel(file) {
  const range = selectionRange.value
  if (range && range.files === listShown.value) {
    const index = indexOfFile(file.file_id)
    return index >= range.first && index <= range.last
  }
  return explicitSelSet.value.has(file.file_id)
}

// 在 listShown 中选中 [fromId, toId] 区间（含端点）
function selectRange(fromId, toId) {
  const list = listShown.value
  const a = indexOfFile(fromId)
  const b = indexOfFile(toId)
  if (a < 0 || b < 0) return
  const [lo, hi] = a < b ? [a, b] : [b, a]
  selectionRange.value = { files: list, first: lo, last: hi }
}

function toggleSel(f, e) {
  // 区间选择模式：第一次点定起点，第二次点选中区间并退出
  if (rangIsSelecting.value) {
    if (!rangAnchor.value) { rangAnchor.value = f.file_id; focusId.value = f.file_id; selectionAnchorId.value = f.file_id; return }
    selectRange(rangAnchor.value, f.file_id)
    rangIsSelecting.value = false
    rangAnchor.value = ''
    focusId.value = f.file_id
    return
  }
  // Shift+点击：以上次焦点为锚点选区间（标准桌面行为）
  const anchor = selectionAnchorId.value || focusId.value
  if (e && e.shiftKey && anchor && anchor !== f.file_id && fileIndexes.value.has(anchor)) {
    selectRange(anchor, f.file_id)
    focusId.value = f.file_id
    return
  }
  focusId.value = f.file_id
  selectionAnchorId.value = f.file_id
  if (e && (e.ctrlKey || e.metaKey)) {
    const i = selected.value.findIndex((s) => s.file_id === f.file_id)
    selected.value = i >= 0 ? selected.value.filter((_, index) => index !== i) : [...selected.value, f]
  } else {
    selected.value = [f]
  }
}

function clearSelection() {
  selected.value = []
  rangIsSelecting.value = false
  rangAnchor.value = ''
  selectionAnchorId.value = ''
}

const selectionTools = ref(null)
function clearToolbarSelection() {
  clearSelection()
  selectionTools.value?.querySelector('.dropbtn')?.focus({ preventScroll: true })
}

function onListBackgroundClick(event) {
  if (!event.target.closest('.fileitem, .griditem')) clearSelection()
}
function onListFocus() {
  if (focusId.value && fileIndexes.value.has(focusId.value)) return
  const target = selected.value.at(-1) || listShown.value[0]
  if (target) focusId.value = target.file_id
}

function toggleRangSelect() {
  rangIsSelecting.value = !rangIsSelecting.value
  rangAnchor.value = ''
}

const listShown = computed(() => mode.value === 'favorite' ? favoriteFiles.value : displayFiles.value)
const fileIndexes = computed(() => new Map(listShown.value.map((file, index) => [file.file_id, index])))
function indexOfFile(id) { return fileIndexes.value.get(id) ?? -1 }
function retainScrollAnchor(list, previous) {
  const el = listEl.value
  if (!el || restoringListScroll || listScrollKey !== currentScrollKey() || list.length <= VIRTUAL_THRESHOLD || previous.length <= VIRTUAL_THRESHOLD) return
  const top = el.scrollTop
  if (top <= 0) return
  const grid = viewMode.value === 'grid'
  const columns = grid ? Math.max(1, gridColumnCount.value) : 1
  const pitch = grid ? gridRowPitch.value : LIST_ROW_PITCH
  const first = Math.floor(top / pitch) * columns
  const end = Math.min(previous.length, first + VIRTUAL_OVERSCAN * columns)
  for (let index = first; index < end; index++) {
    const current = indexOfFile(previous[index].file_id)
    if (current < 0) continue
    const delta = (Math.floor(current / columns) - Math.floor(index / columns)) * pitch
    if (!delta) return
    const target = Math.max(0, top + delta)
    restoringListScroll = true
    virtualScrollTop.value = target
    nextTick(() => {
      if (el !== listEl.value) return
      el.scrollTop = target
      restoringListScroll = false
      onListScroll()
    })
    return
  }
}
watch([listShown, sortKey, sortAsc], ([list, key, ascending], [previous, oldKey, oldAscending]) => {
  if (list === previous) return
  if (key === oldKey && ascending === oldAscending) retainScrollAnchor(list, previous)
  if (!selected.value.length) return
  const next = selected.value.map((file) => list[indexOfFile(file.file_id)]).filter(Boolean)
  if (selectionRange.value || next.length !== selected.value.length || next.some((file, index) => file !== selected.value[index])) selected.value = next
})

// 大目录只保留视口附近的行/卡片，数据排序、选择和事件仍使用完整 listShown。
// 仅改变渲染数量，不改变现有项目的 CSS 或尺寸。
const listVirtualized = computed(() => viewMode.value === 'list' && listShown.value.length > VIRTUAL_THRESHOLD)
const gridVirtualized = computed(() => viewMode.value === 'grid' && listShown.value.length > VIRTUAL_THRESHOLD)
function virtualRange(total, pitch) {
  if (!total) return { start: 0, end: 0 }
  const viewport = Math.max(virtualViewportHeight.value, pitch * 8)
  const start = Math.min(total - 1, Math.max(0, Math.floor(Math.max(0, virtualScrollTop.value) / pitch) - VIRTUAL_OVERSCAN))
  const end = Math.min(total, Math.max(start + 1, Math.ceil((virtualScrollTop.value + viewport) / pitch) + VIRTUAL_OVERSCAN))
  return { start, end }
}
// 像素滚动未跨越行边界时复用窗口，避免重新格式化文件并更新整片视口。
function stableWindow(previous, next) {
  return previous?.start === next.start && previous?.end === next.end ? previous : next
}
const listWindow = computed(previous => stableWindow(previous, listVirtualized.value ? virtualRange(listShown.value.length, LIST_ROW_PITCH) : { start: 0, end: listShown.value.length }))
const gridWindow = computed(previous => {
  const total = listShown.value.length
  const cols = Math.max(1, gridColumnCount.value)
  if (!gridVirtualized.value) return stableWindow(previous, { start: 0, end: total })
  const rows = virtualRange(Math.ceil(total / cols), gridRowPitch.value)
  return stableWindow(previous, { start: rows.start * cols, end: Math.min(total, rows.end * cols) })
})
const listRenderRows = computed(previous => renderRows(listShown.value, listWindow.value, previous))
const gridRenderRows = computed(previous => renderRows(listShown.value, gridWindow.value, previous))
function enrichVisibleRows(rendered, start) {
  const favSet = favoriteIDs.value
  const fallbackStarred = !favoritesLoaded.value || Boolean(favoriteError.value)
  const cutSet = cutClipboardIDs.value
  const focused = focusId.value
  const rangeAnchor = rangIsSelecting.value ? rangAnchor.value : ''
  return rendered.rows.map((row, offset) => {
    const file = row.f
    const index = start + offset
    const selectedRow = isSelIndex(file, index)
    const fav = favSet.has(file.file_id) || (fallbackStarred && !!file.starred)
    return {
      ...row,
      index,
      selected: selectedRow,
      fav,
      focused: focused === file.file_id,
      anchor: rangeAnchor === file.file_id,
      cut: cutSet.has(file.file_id),
    }
  })
}
const listVisibleRows = computed(() => enrichVisibleRows(listRenderRows.value, listWindow.value.start))
const gridVisibleRows = computed(() => enrichVisibleRows(gridRenderRows.value, gridWindow.value.start))
const focusedOptionId = computed(() => {
  const index = focusedFileIndex.value
  const range = viewMode.value === 'grid' ? gridWindow.value : listWindow.value
  return index >= range.start && index < range.end ? `${fileOptionPrefix}-${index}` : undefined
})
const focusedFileIndex = computed(() => focusId.value ? indexOfFile(focusId.value) : -1)
const listVirtualTop = computed(() => listWindow.value.start * LIST_ROW_PITCH)
const listVirtualBottom = computed(() => Math.max(0, (listShown.value.length - listWindow.value.end) * LIST_ROW_PITCH))
function gridSpacerHeight(rows) {
  return Math.max(0, rows * gridRowPitch.value - gridRowGap.value)
}
const gridVirtualTop = computed(() => gridSpacerHeight(Math.floor(gridWindow.value.start / Math.max(1, gridColumnCount.value))))
const gridVirtualBottom = computed(() => {
  const cols = Math.max(1, gridColumnCount.value)
  const totalRows = Math.ceil(listShown.value.length / cols)
  const renderedRows = Math.ceil((gridWindow.value.end - gridWindow.value.start) / cols)
  return gridSpacerHeight(totalRows - Math.floor(gridWindow.value.start / cols) - renderedRows)
})
function revealRow(index) {
  const el = listEl.value
  if (!el || index < 0) return
  const isGrid = viewMode.value === 'grid'
  const virtualized = isGrid ? gridVirtualized.value : listVirtualized.value
  if (virtualized) {
    const row = isGrid ? Math.floor(index / Math.max(1, gridColumnCount.value)) : index
    const pitch = isGrid ? gridRowPitch.value : LIST_ROW_PITCH
    const top = row * pitch + (Number.parseFloat(getComputedStyle(el).paddingTop) || 0)
    const height = isGrid ? pitch - gridRowGap.value : pitch
    if (row === 0) el.scrollTop = 0
    else if (top < el.scrollTop) el.scrollTop = top
    else if (top + height > el.scrollTop + el.clientHeight) el.scrollTop = Math.max(0, top + height - el.clientHeight)
    virtualScrollTop.value = el.scrollTop
  }
  nextTick(() => {
    if (el !== listEl.value || focusedFileIndex.value !== index) return
    const item = document.getElementById(`${fileOptionPrefix}-${index}`)
    if (!item || !el.contains(item)) return
    const bounds = el.getBoundingClientRect()
    const row = item.getBoundingClientRect()
    if (row.top < bounds.top || row.bottom > bounds.bottom) item.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  })
}

function moveFileFocus(index, extendSelection = false) {
  const targetId = listShown.value[index].file_id
  if (extendSelection) {
    const anchor = selectionAnchorId.value
    selectionAnchorId.value = fileIndexes.value.has(anchor) ? anchor : focusedFileIndex.value < 0 ? targetId : focusId.value
    selectRange(selectionAnchorId.value, targetId)
  } else {
    selectionAnchorId.value = targetId
  }
  focusId.value = targetId
  revealRow(index)
}
const allSelected = computed(() => listShown.value.length > 0 && selectedCount.value === listShown.value.length)

function selectAll() {
  const files = listShown.value
  if (!files.length) { selected.value = []; return }
  selectionRange.value = { files, first: 0, last: files.length - 1 }
}
function invertSel() { selected.value = listShown.value.filter((f) => !isSel(f)) }

const selectionMenuItems = computed(() => [
  { icon: 'check', label: '全选', action: 'all', disabled: allSelected.value },
  { icon: 'refresh', label: '反向选择', action: 'invert' },
  { icon: 'list', label: rangIsSelecting.value ? '退出区间选择' : '区间选择', action: 'range', disabled: !listShown.value.length },
  selectedCount.value && { sep: true },
  selectedCount.value && { icon: 'close', label: '取消选择', action: 'clear' },
].filter(Boolean))
function onSelectionPick(action) {
  if (action === 'all') selectAll()
  else if (action === 'clear') clearSelection()
  else if (action === 'range') toggleRangSelect()
  else if (action === 'invert') invertSel()
}

const FileVersions = defineAsyncComponent(() => import('../components/FileVersions.vue'))
function versionMenu(items) {
  if (!caps.value.versions || mode.value === 'trash' || items.length !== 1 || items[0]?.isDir || !items[0]?.file_id) return null
  return { icon: 'clock', label: '历史版本', action: 'versions' }
}
function showVersions(items) {
  if (!versionMenu(items)) return
  modalFile.value = items[0]
  modal.value = 'versions'
}

function supportsCopy(items) {
  if (!caps.value.copy) return false
  const range = !items && selectionRange.value
  const files = items || range?.files || explicitSelection.value
  const first = range ? range.first : 0
  const last = range ? range.last : files.length - 1
  for (let i = first; i <= last; i++) {
    if (files[i].copy_blocked || (last > first && files[i].copy_single_only)) return false
  }
  return true
}
function exportable(file) {
  return !!(caps.value.export && file?.export_formats?.length && !file.isDir)
}
const exportSelection = computed(() => selectedCount.value === 1 && exportable(selected.value[0]))
const exportFormat = ref('')
function openExport(file) {
  if (!exportable(file) || mode.value === 'trash') return
  modalFile.value = file
  exportFormat.value = file.export_formats[0]
  modal.value = 'export'
}
async function openExportSource() {
  try { await openCloudEditor(uid.value, did.value, modalFile.value.file_id) }
  catch (cause) { emit('toast', `无法打开网页编辑器：${String(cause)}`, 'error') }
}
async function exportDocument() {
  if (modalBusy.value || !exportable(modalFile.value)) return
  const file = modalFile.value
  modalBusy.value = true
  try {
    const path = await ExportFile(uid.value, did.value, file.file_id, exportFormat.value)
    if (!path || modalFile.value !== file || modal.value !== 'export') return
    modal.value = null
    emit('toast', `文档已导出到 ${path}`, 'success')
  } catch (failure) {
    emit('toast', `导出失败：${String(failure)}`, 'error')
  } finally { modalBusy.value = false }
}
const selectedMoreItems = computed(() => [
  selectedCount.value === 1 && versionMenu(selected.value),
  props.dual && caps.value.createShare && { icon: 'share', label: '分享', action: 'share' },
  props.dual && caps.value.rename && { icon: 'pencil', label: '重命名', action: 'rename' },
  props.dual && { icon: 'star', label: allSelectedFav.value ? '移出收藏' : '加入收藏', action: 'favorite' },
  props.dual && canMigrate.value && { icon: 'migrate', label: '迁移', action: 'migrate' },
  caps.value.download && selected.value.some(file => file.isDir) && { icon: 'download', label: '下载（跳过同名文件夹）', action: 'download-skip' },
  mode.value === 'list' && { icon: 'copy', label: '复制到剪贴板', action: 'clipboard-copy' },
  mode.value === 'list' && { icon: 'move', label: '剪切到剪贴板', action: 'clipboard-cut' },
  mode.value === 'list' && fileClipboard.value && { icon: 'copy', label: '粘贴到当前目录', action: 'clipboard-paste' },
  mode.value === 'list' && fileClipboard.value && { icon: 'close', label: '清空文件剪贴板', action: 'clipboard-clear' },
  selected.value.length === 1 && { icon: 'copy', label: '复制文件名', action: 'copyname' },
  selected.value.length === 1 && { icon: 'info', label: '属性', action: 'detail' },
].filter(Boolean))
const getSelectedMoreItems = () => selectedMoreItems.value
function onSelectedMorePick(action) {
  if (action === 'versions') return showVersions(selected.value)
  if (action === 'share') openShareModal()
  else if (action === 'rename') openRenameSelected()
  else if (action === 'migrate') openMigrateSelected()
  else if (action === 'favorite') toggleFav(selected.value[0])
  else if (action === 'download-skip') doDownload(null, true)
  else if (action === 'clipboard-copy') copyToFileClipboard(false)
  else if (action === 'clipboard-cut') copyToFileClipboard(true)
  else if (action === 'clipboard-paste') pasteFiles()
  else if (action === 'clipboard-clear') clearFileClipboard()
  else if (action === 'move') { modalFile.value = [...selected.value]; modal.value = 'movedir' }
  else if (action === 'copy') { modalFile.value = [...selected.value]; modal.value = 'copydir' }
  else if (action === 'copyname' && selected.value[0]) copyText(selected.value[0].name).then(() => emit('toast', '已复制文件名', 'success'))
  else if (action === 'detail' && selected.value[0]) { modalFile.value = selected.value[0]; modal.value = 'detail' }
}
function openRenameSelected() {
  if (!caps.value.rename || !selected.value.length) return
  if (selected.value.length === 1) {
    modalFile.value = selected.value[0]
    inputText.value = selected.value[0].name
    modal.value = 'rename'
  } else {
    modalFile.value = [...selected.value]
    modal.value = 'renamemulti'
  }
}
function openMigrateSelected() {
  if (!canMigrate.value || !selected.value.length) return
  modalFile.value = [...selected.value]
  migrateTarget.value = ''
  migrateDir.value = 'root'
  migrateDirName.value = '根目录'
  migrateDirPick.value = false
  modal.value = 'migrate'
}

// ---------- 打开 ----------
async function openFile(file) {
  if (mode.value === 'trash') { emit('toast', '回收站中的文件无法打开', 'error'); return }
  if (file.isDir) { openDir(file); return }
  if (exportable(file)) { openExport(file); return }
  const kind = openKindOf(file, caps.value)
  if (kind === 'download') {
    askConfirm(`“${file.name}”暂不支持在线预览，是否下载到本地查看？`, () => doDownload([file]), { okText: '下载', title: '暂不支持预览' })
  } else {
    try {
      const accountId = uid.value, driveId = did.value, parentId = file.parent_file_id || dirId.value
      const openedPath = mode.value === 'list' && parentId === dirId.value
        ? pathStack.value.map(part => ({ ...part })) : [{ id: parentId, name: '所在目录' }]
      const prefs = getPrefs()
      // 仅媒体预览需要同目录同类文件用于上下集/切图；视频模式同时保留同目录外挂字幕文件。
      const SUBTITLE_EXTS = new Set(['srt', 'vtt', 'ass', 'ssa', 'sup'])
      const siblingFiles = (kind === 'image' || kind === 'audio' || kind === 'video')
        ? listShown.value.filter(candidate => {
          if (candidate.isDir) return false
          if (openKindOf(candidate, caps.value) === kind) return true
          if (kind === 'video') {
            const name = String(candidate.name || '').toLowerCase()
            const dot = name.lastIndexOf('.')
            return dot > 0 && SUBTITLE_EXTS.has(name.slice(dot + 1))
          }
          return false
        })
        : []
      await openPreviewWindow({
        account: { user_id: uid.value, drive_id: did.value },
        file, files: siblingFiles, capabilities: caps.value, kind,
        preferences: { ...Object.fromEntries(['defaultVolume', 'defaultSpeed', 'seekStep', 'autoCloseOnEnd', 'autoLoadSubtitles', 'oledBackground', 'themeStyle'].map(key => [key, prefs[key]])), theme: document.documentElement.classList.contains('dark') ? 'dark' : 'light' },
      })
      recordRecentItem({ userId: accountId, driveId, fileId: file.file_id, dirId: parentId, name: file.name, isDir: false, path: openedPath })
    } catch (error) { emit('toast', `打开预览窗口失败：${String(error)}`, 'error') }
  }
}

// ---------- 操作 ----------
function selIds() { return selected.value.map((f) => f.file_id) }

let running = false
async function run(fn, okMsg, opts = {}) {
  if (running) { emit('toast', '上一操作仍在进行，请稍候', 'info'); return false }
  running = true
  const snapUid = uid.value, snapDid = did.value, snapMode = mode.value, snapDir = dirId.value
  try {
    const origin = currentViewKey()
    await fn()
    if (okMsg) emit('toast', okMsg, 'success')
    const removedIds = Array.isArray(opts.removeIds) ? opts.removeIds : []
    if (removedIds.length) {
      recordDeletedTombstones(snapUid, snapDid, removedIds, origin)
      if (snapUid === uid.value && snapDid === did.value && snapMode === mode.value && snapDir === dirId.value) {
        applyOptimisticRemove(removedIds)
      }
    }
    const extraModes = Array.isArray(opts.extraModes) ? opts.extraModes : []
    await invalidateDirCache(snapUid, snapDid, snapMode, snapDir, extraModes)
    if (snapUid === uid.value && snapDid === did.value) {
      const sameView = origin === currentViewKey()
      if (sameView) refresh()
      if (!sameView || snapMode !== 'favorite') loadFavorites()
    }
    return true
  } catch (e) {
    if (opts.removeIds?.length && uid.value === snapUid && did.value === snapDid && mode.value === snapMode && dirId.value === snapDir) {
      await invalidateDirCache(snapUid, snapDid, snapMode, snapDir, opts.extraModes)
      void refresh()
    }
    emit('toast', String(e), 'error')
    return false
  } finally {
    running = false
  }
}

// 下载：直接入队，停留当前页 + toast，不弹确认框、不跳转传输页
async function doDownload(list, skipExisting = false) {
  const targets = uniqueFileSelection(list || selected.value)
  if (targets.some(exportable)) {
    if (targets.length === 1) openExport(targets[0])
    else emit('toast', '选区包含需要单独导出的原生文档，请分别操作', 'warn')
    return
  }
  if (!targets.length) { emit('toast', '请选择要下载的文件或文件夹', 'error'); return }
  if (running) { emit('toast', '上一操作仍在进行，请稍候', 'info'); return }
  running = true
  const snapUid = uid.value, snapDid = did.value
  let completed = 0
  let skipped = 0
  let firstError = null
  try {
    for (const file of targets) {
      try {
        if (file.isDir && skipExisting) {
          if (await downloadFolder(snapUid, snapDid, file, true)) skipped++
          else completed++
        } else {
          await download(snapUid, snapDid, file)
          completed++
        }
      } catch (error) { firstError ||= error }
    }
    if (firstError) emit('toast', `已加入下载队列 ${completed}/${targets.length} 项${skipped ? `，跳过 ${skipped} 项` : ''}；失败：${String(firstError)}`, 'error')
    else emit('toast', `已加入下载队列 ${completed} 项${skipped ? `，跳过同名文件夹 ${skipped} 项` : ''}`, 'success')
  } finally {
    running = false
  }
}

function targets(file) {
  return file && isSel(file) && selected.value.length > 1 ? selected.value : [file]
}

// ---------- 收藏（后端按网盘能力选择云端或本地） ----------
const favoriteIDs = computed(() => new Set(favorites.value.map(file => file.file_id)))
function isFav(file) { return !!file && (favoriteIDs.value.has(file.file_id) || ((!favoritesLoaded.value || favoriteError.value) && !!file.starred)) }
function removingFavorites(file) { return targets(file).filter(Boolean).every(isFav) }

async function toggleFav(file, items = targets(file)) {
  const list = items.filter(Boolean)
  if (running || !list.length) return
  const snapUid = uid.value, snapDid = did.value
  const removing = list.every(isFav)
  let completed = 0
  running = true
  favoriteLoadSeq++
  try {
    for (const f of list) {
      if (removing) await RemoveFavorite(snapUid, snapDid, f.file_id)
      else await AddFavorite(snapUid, snapDid, { file_id: f.file_id, name: f.name, isDir: !!f.isDir, user_id: snapUid, drive_id: snapDid, file: f })
      completed++
    }
    emit('toast', removing ? '已移出收藏' : '已加入收藏', 'success')
  } catch (e) {
    emit('toast', `${completed ? `已完成 ${completed}/${list.length} 项，` : ''}${String(e)}`, 'error')
  } finally {
    if (!viewDisposed && snapUid === uid.value && snapDid === did.value) await loadFavorites()
    running = false
  }
}

// ---------- 右键菜单 ----------
function onCtx(e, file) {
  // 标准文件管理器行为：右键未选中项时先将其变为唯一选中并聚焦，
  // 避免菜单作用于一个没有任何高亮的文件（ targets() 据此取操作对象）
  if (file && file.file_id && !isSel(file)) {
    selected.value = [file]
    focusId.value = file.file_id
    selectionAnchorId.value = file.file_id
  }
  const files = [...targets(file)]
  const menuState = { x: e.clientX, y: e.clientY, file, files }
  if (mode.value === 'trash') {
    menu.value = {
      ...menuState,
      items: [
        files.length > 1 && { header: `已选 ${files.length} 项` },
        caps.value.trashRestore ? { icon: 'restore', label: '还原', action: 'restore' } : null,
        caps.value.permanentDelete ? { icon: 'x-circle', label: '彻底删除', danger: true, action: 'delete' } : null,
      ].filter(Boolean),
    }
    return
  }
  const list = [
    files.length > 1 && { header: `已选 ${files.length} 项` },
    versionMenu(files),
    files.length === 1 && exportable(file) ? { icon: 'download', label: '导出为…', action: 'export' } : caps.value.download && { icon: 'download', label: '下载', action: 'download' },
    caps.value.download && targets(file).some(item => item.isDir) && { icon: 'download', label: '下载（跳过同名文件夹）', action: 'download-skip' },
    caps.value.createShare && { icon: 'share', label: '分享', action: 'share' },
    { icon: 'star', label: removingFavorites(file) ? '移出收藏' : '加入收藏', action: 'fav' },
    { sep: true },
    mode.value === 'list' && { icon: 'copy', label: '复制到剪贴板', action: 'clipboard-copy' },
    mode.value === 'list' && { icon: 'move', label: '剪切到剪贴板', action: 'clipboard-cut' },
    mode.value === 'list' && fileClipboard.value && { icon: 'copy', label: '粘贴到当前目录', action: 'clipboard-paste' },
    caps.value.move && { icon: 'move', label: '移动到…', action: 'move' },
    supportsCopy(files) && { icon: 'copy', label: '复制到…', action: 'copy' },
    canMigrate.value && { icon: 'migrate', label: '迁移到其他网盘…', action: 'migrate' },
    caps.value.rename && selected.value.length === 1 && { icon: 'pencil', label: '重命名', action: 'rename' },
    caps.value.rename && selected.value.length > 1 && { icon: 'pencil', label: `批量重命名 (${selected.value.length})`, action: 'renamemulti' },
    { sep: true },
    caps.value.recycleBin && mode.value !== 'trash' && { icon: 'trash', label: '移入回收站', danger: true, action: 'trash' },
    caps.value.permanentDelete && { icon: 'x-circle', label: '彻底删除', danger: true, action: 'delete' },
    { sep: true },
    { icon: 'copy', label: '复制文件名', action: 'copyname' },
    { icon: 'info', label: '属性', action: 'detail' },
  ].filter(Boolean)
  menu.value = { ...menuState, items: list }
}

function onMenuSelect(action) {
  const { file, files: list } = menu.value
  const ids = list.map((f) => f.file_id)
  menu.value = null
  switch (action) {
    case 'tree-delete': {
      const user = uid.value, drive = did.value, parent = treeParents.value[file.file_id]
      askConfirm('将彻底删除文件夹「' + file.name + '」及其中全部内容。此操作不可撤销。确定删除？', async () => {
        if (user !== uid.value || drive !== did.value || file.file_id === rootKey.value) return
        const ok = await run(() => remove(user, drive, ids), '已彻底删除文件夹', { removeIds: ids })
        if (!ok || user !== uid.value || drive !== did.value) return
        if (parent) {
          if (tree.value[parent]) tree.value[parent] = tree.value[parent].filter(item => item.file_id !== file.file_id)
          await invalidateDirCache(user, drive, 'list', parent)
        }
        if (user !== uid.value || drive !== did.value) return
        delete tree.value[file.file_id]
        if (mode.value === 'list' && (dirId.value === file.file_id || pathStack.value.some(item => item.id === file.file_id))) {
          if (!parent || parent === rootKey.value) goHome()
          else selectTreeNode(parent, treeNames.value[parent])
        }
      }, { danger: true, title: '彻底删除文件夹', okText: '彻底删除' })
      break
    }
    case 'treeopen': selectTreeNode(file.file_id, file.name); break
    case 'treerefresh': {
      delete tree.value[file.file_id]
      expanded.value[file.file_id] = false
      if (treeSelected.value === file.file_id || dirId.value === file.file_id) load(file.file_id)
      break
    }
    case 'versions': showVersions(list); break
    case 'export': openExport(file); break
    case 'download': doDownload(list); break
    case 'download-skip': doDownload(list, true); break
    case 'clipboard-copy': copyToFileClipboard(false, list); break
    case 'clipboard-cut': copyToFileClipboard(true, list); break
    case 'clipboard-paste': pasteFiles(); break
    case 'open': openFile(file); break
    case 'share': openShareDialog(list); break
    case 'fav': toggleFav(file, list); break
    case 'rename':
      if (list.length !== 1) { emit('toast', '单次只能重命名单个文件', 'error'); return }
      modalFile.value = file
      inputText.value = file.name
      modal.value = 'rename'
      break
    case 'renamemulti':
      modalFile.value = list
      modal.value = 'renamemulti'
      break
    case 'move': modalFile.value = list; modal.value = 'movedir'; break
    case 'copy': modalFile.value = list; modal.value = 'copydir'; break
    case 'migrate':
      if (!canMigrate.value) { emit('toast', '暂无支持接收迁移的目标网盘账号', 'error'); return }
      modalFile.value = list; migrateTarget.value = ''; migrateDir.value = 'root'; migrateDirName.value = '根目录'; migrateDirPick.value = false; modal.value = 'migrate'; break
    case 'trash': requestTrash(ids); break
    case 'delete':
      askConfirm(`确定彻底删除选中的 ${list.length} 项？此操作不可撤销。`, () => run(() => remove(uid.value, did.value, ids), '已彻底删除', { removeIds: ids, extraModes: ['trash', 'list'] }), { danger: true, title: '彻底删除' })
      break
    case 'restore': run(() => restore(uid.value, did.value, ids), '已还原', { removeIds: ids, extraModes: ['list'] }); break
    case 'copyname': copyText(file.name).then(() => emit('toast', '已复制文件名', 'success')); break
    case 'detail': modalFile.value = file; modal.value = 'detail'; break
  }
}

// ---------- 弹窗动作 ----------
async function doMkdir() {
  const name = inputText.value.trim()
  if (!name || modalBusy.value || mode.value !== 'list' || !caps.value.createFolder) return
  modalBusy.value = true
  try {
    if (await run(async () => {
      const r = await mkdir(uid.value, did.value, dirId.value, name)
      if (r && r.error) throw new Error(r.error)
    }, '文件夹已创建')) {
      modal.value = null
      inputText.value = ''
    }
  } finally { modalBusy.value = false }
}

async function doRename() {
  const name = inputText.value.trim()
  if (!name || !modalFile.value || modalBusy.value) return
  const file = modalFile.value
  modalBusy.value = true
  try {
    if (await run(() => rename(uid.value, did.value, file.file_id, name), '已重命名')) {
      modal.value = null
      inputText.value = ''
    }
  } finally { modalBusy.value = false }
}

// 有效期选项（天数）统一转为标准 UTC RFC3339（无毫秒），兼容全网盘 API 与 share-expiry 解析
function shareExpireAt(days) {
  const d = Number(days)
  if (!days || !Number.isFinite(d) || d <= 0) return undefined
  return new Date(Date.now() + d * 86400000).toISOString().replace(/\.\d{3}Z$/, 'Z')
}

async function doShare() {
  const list = modalFile.value
  if (!list || modalBusy.value) return
  modalBusy.value = true
  try {
    if (await run(async () => {
      const item = await createShare(uid.value, did.value, {
        fileIds: list.map((f) => f.file_id),
        fileRefs: list.map((f) => ({ id: f.file_id, isDir: !!f.isDir })),
        shareName: shareForm.value.name,
        expiration: shareExpireAt(shareForm.value.expiration),
        password: shareForm.value.password || undefined,
      })
      const url = item && (item.share_url || item.share_msg || item.full_share_msg)
      const password = item?.share_pwd || ''
      if (url) {
        const text = password ? `${url}\n提取码: ${password}` : url
        const copied = await copyText(text)
        emit('toast', copied ? '分享链接已复制到剪贴板' : '分享已创建，复制链接失败', copied ? 'success' : 'warn')
      } else {
        emit('toast', '分享已创建，未获取到链接', 'warn')
      }
      setPref('lastSharePrefs', { expiration: shareForm.value.expiration || '', password: shareForm.value.password || '' })
    }, null)) {
      modal.value = null
    }
  } finally { modalBusy.value = false }
}

// 上传：原生文件/目录选择器（选择文件夹时后端递归入队），停留当前页 + toast
const conflictModal = ref(null) // { names, onPolicy }
function uploadDestination() { return { user: uid.value, drive: did.value, dir: dirId.value } }
function uploadDestinationMatches(destination) {
  return props.account && mode.value === 'list' && destination.user === uid.value && destination.drive === did.value && destination.dir === dirId.value
}

function copyToFileClipboard(moving, list = selected.value) {
  if (mode.value !== 'list' || !setFileClipboard({ ...snapshot(), label: accountName(props.account), files: list }, moving)) {
    emit('toast', '请选择文件；正在迁移时无法复制', 'warn')
    return
  }
  emit('toast', `已${moving ? '剪切' : '复制'} ${fileClipboard.value.files.length} 项，可切换目录或账号后粘贴`, 'success')
}

function pasteFiles(moveOverride = false) {
  const source = fileClipboard.value
  if (!source || clipboardBusy.value) return
  if (source.jobId) { emit('toast', '跨盘迁移已提交，请在传输页查看或继续任务', 'warn'); return }
  const moving = source.moving || moveOverride
  const target = snapshot()
  const pending = moving ? source : clipboardPasteSource(source, target)
  if (!pending.files.length) { emit('toast', '所选文件已在当前目录中', 'info'); return }
  const problem = transferProblem(pending, target, props.providers, moving)
  if (problem) { emit('toast', problem, 'warn'); return }
  const label = `${source.label || source.account.user_id} / ${pending.files.length} 项`
  const destination = `${accountName(props.account)} / ${crumbs.value.map(part => part.name).join(' / ')}`
  const conflict = sameSpace(source, target) ? '同名文件将由网盘直接处理或覆盖。' : '跨盘同名文件将自动重命名保留。'
  askConfirm(`${moving ? '移动' : '复制'} ${label} 到 ${destination}？${conflict}`, async () => {
    if (clipboardBusy.value || fileClipboard.value !== source) return
    clipboardBusy.value = true
    try {
      const result = await transferFiles(pending, target, props.providers, moving)
      if (result.queued) {
        fileClipboard.value = { ...source, moving, jobId: result.job?.id, jobStatus: 'running' }
        try {
          const jobs = await ListMigrateJobs()
          clipboardMigrationEvent(jobs?.find(job => job.id === result.job?.id))
        } catch { }
        emit('toast', '已提交跨盘迁移，可在传输页查看进度', 'success', { tab: 'transfer' })
      } else {
        if (moving) retainClipboardFiles(source, result.completed)
        else if (sameSpace(source, target)) rememberClipboardCopy(source, target, result.completed, true)
        emit('toast', moving ? '已移动到目标目录' : copyConfirmation(result.receipts), 'success')
      }
      invalidateDirCache(source.account.user_id, source.account.drive_id, 'list', source.dirId)
      invalidateDirCache(target.account.user_id, target.account.drive_id, 'list', target.dirId)
      if (target.account.user_id === uid.value && target.dirId === dirId.value) refresh()
    } catch (error) {
      if (error.completedIDs?.length) {
        if (moving) retainClipboardFiles(source, error.completedIDs)
        else if (sameSpace(source, target)) rememberClipboardCopy(source, target, error.completedIDs)
      }
      if (error.completedIDs?.length) {
        invalidateDirCache(source.account.user_id, source.account.drive_id, 'list', source.dirId)
        invalidateDirCache(target.account.user_id, target.account.drive_id, 'list', target.dirId)
        if (target.account.user_id === uid.value && target.dirId === dirId.value) refresh()
      }
      emit('toast', error.completedIDs?.length ? `已完成 ${error.completedIDs.length} 项，剩余项目可在此目录重试：${String(error)}` : String(error), 'error')
    } finally { clipboardBusy.value = false }
  }, { title: '粘贴文件', okText: moving ? '移动' : '复制' })
}
function ensureUploadDestination(destination) {
  if (uploadDestinationMatches(destination)) return true
  emit('toast', '上传目标已切换，请重新选择文件', 'warn')
  return false
}
watch([uid, did, dirId, mode], () => {
  if (modal.value === 'trash-choice') modal.value = null
  if (conflictModal.value) conflictModal.value.onPolicy(null)
})

async function checkUploadConflict(paths, destination) {
  const existing = new Set()
  try {
    const res = await listDir(destination.user, destination.drive, destination.dir)
    const remoteFiles = Array.isArray(res) ? res : res?.files
    if (!Array.isArray(remoteFiles)) throw new Error('目录数据格式不正确')
    for (const f of remoteFiles) existing.add(f.name)
  } catch (error) {
    if (uploadDestinationMatches(destination)) emit('toast', `无法检查同名文件，上传已取消：${String(error)}`, 'error')
    return null
  }
  if (!uploadDestinationMatches(destination)) return null
  const clashes = []
  for (const p of paths) {
    const name = p.split(/[/\\]/).pop()
    if (existing.has(name)) clashes.push(name)
  }
  if (clashes.length === 0) return uploadConflictPolicies.value.includes('overwrite') ? 'overwrite' : uploadConflictPolicies.value[0] || 'rename'
  return new Promise((resolve) => {
    conflictModal.value = {
      names: clashes,
      onPolicy: (policy) => { conflictModal.value = null; resolve(policy) },
    }
  })
}

async function validateUploadSelection(paths, destination) {
  try {
    await validateUploadFiles(destination.user, destination.drive, paths)
    return true
  } catch (e) {
    if (!uploadDestinationMatches(destination)) return ensureUploadDestination(destination)
    emit('toast', String(e), 'error')
    return false
  }
}

async function enqueueUpload(paths, destination, message) {
  if (!paths?.length || !ensureUploadDestination(destination)) return
  if (!await validateUploadSelection(paths, destination) || !ensureUploadDestination(destination)) return
  const policy = await checkUploadConflict(paths, destination)
  if (!ensureUploadDestination(destination) || !policy) return
  await run(() => uploadFiles(destination.user, destination.drive, destination.dir, policy, paths), message)
}

async function pickUploadFiles() {
  const destination = uploadDestination()
  let paths
  try { paths = await PickFiles('选择要上传的文件') } catch { return }
  if (paths?.length) await enqueueUpload(paths, destination, `已加入上传队列（${paths.length} 项）`)
}
async function pickUploadFolder() {
  const destination = uploadDestination()
  let dir
  try { dir = await PickDirectory('选择要上传的文件夹', '') } catch { return }
  if (dir) await enqueueUpload([dir], destination, '文件夹已加入上传队列')
}

async function doOffline() {
  const url = inputText.value.trim()
  if (!url || modalBusy.value) return
  modalBusy.value = true
  try {
    if (await run(() => OfflineDownload(uid.value, did.value, url, ''), '已提交云离线任务')) {
      modal.value = null
      inputText.value = ''
    }
  } finally { modalBusy.value = false }
}

async function onDirPicked(target) {
  const which = modal.value
  const list = modalFile.value
  modal.value = null
  if (!list) return
  const ids = list.map((f) => f.file_id)
  if (which === 'movedir') {
    await run(() => move(uid.value, did.value, ids, target.id), '已移动', { removeIds: target.id !== dirId.value ? ids : [] })
    await invalidateDirCache(uid.value, did.value, 'list', target.id)
  } else if (which === 'copydir') {
    await run(async () => {
      const receipts = await copy(uid.value, did.value, ids, target.id)
      if (!Array.isArray(receipts) || receipts.length !== ids.length) throw new Error('网盘未确认全部副本，请核对目标目录')
      emit('toast', copyConfirmation(receipts), 'success')
    })
    await invalidateDirCache(uid.value, did.value, 'list', target.id)
  }
}

const migrateTargetAcc = computed(() => props.accounts.find((a) => a.user_id === migrateTarget.value) || null)
watch([uid, did, modal, modalFile, migrateTarget, () => migrateTargetAcc.value?.drive_id, migrateDir], () => {
  migrationPreviewSeq++
  migrationChecking.value = false
  migrationPreview.value = null
}, { flush: 'sync' })
watch(migrateTargetAcc, (account, previous) => {
  if (account?.user_id === previous?.user_id && account?.drive_id === previous?.drive_id) return
  const meta = providerMetaOf(account, props.providers)
  migrateDir.value = meta.rootKey || 'root'
  migrateDirName.value = meta.rootTitle || '根目录'
  migrateDirPick.value = false
})

async function doMigrate() {
  const targetAcc = props.accounts.find((a) => a.user_id === migrateTarget.value)
  if (!targetAcc) { emit('toast', '请选择目标账号', 'error'); return }
  if (!canReceiveMigration(targetAcc)) { emit('toast', '目标网盘不支持上传，无法迁移', 'error'); return }
  const list = modalFile.value
  if (!list || modalBusy.value) return
  modalBusy.value = true
  try {
    if (await run(
      () => migrateFiles(uid.value, did.value, targetAcc.user_id, targetAcc.drive_id, migrateDir.value || 'root', list.map((f) => f.file_id), false),
      '迁移任务已创建'
    )) {
      modal.value = null
    }
  } finally { modalBusy.value = false }
}

// ---------- 工具条分享 ----------
function openShareDialog(list) {
  if (!caps.value.combinedShare && list.length > 1) {
    emit('toast', '此网盘不支持批量分享，请单选文件', 'warn')
    return
  }
  const lastShare = getPrefs().lastSharePrefs || {}
  const supportedExpirations = new Set(shareExpirationOptions.value.map(o => o.value))
  const rememberedExpiration = supportedExpirations.has(lastShare.expiration) ? lastShare.expiration : defaultShareExpiration()
  shareForm.value = {
    name: list.length === 1 ? list[0].name : `${list.length} 个文件`,
    expiration: rememberedExpiration,
    password: caps.value.sharePassword ? (lastShare.password || '') : '',
  }
  modalFile.value = [...list]
  modal.value = 'share'
}

function openShareModal() { openShareDialog(selected.value) }

function confirmDeleteSelected() {
  if (!selected.value.length) return
  const ids = selIds(), snapUid = uid.value, snapDid = did.value
  askConfirm(`确定彻底删除选中的 ${ids.length} 项？此操作不可撤销。`, () => run(() => remove(snapUid, snapDid, ids), '已彻底删除', { removeIds: ids, extraModes: ['trash', 'list'] }), { danger: true, title: '彻底删除' })
}

function trashSelected() {
  if (selected.value.length) requestTrash(selIds())
}

// ---------- 收藏打开 ----------
function openFav(f) {
  if (f.file) f = favoriteFile(f)
  if (f.isDir) {
    searchReturn.value = null
    mode.value = 'list'
    pathStack.value = [{ id: f.file_id, name: f.name }]
    dirId.value = f.file_id
    treeSelected.value = f.file_id
    selected.value = []
    load(f.file_id).then(() => {
      if (!error.value && dirId.value === f.file_id) recordRecentItem({ userId: uid.value, driveId: did.value, fileId: f.file_id, dirId: f.file_id, name: f.name, isDir: true, path: pathStack.value })
    })
  } else {
    openFile(f)
  }
}

function onRowOpen(f) {
  if (mode.value === 'favorite') openFav(f)
  else openFile(f)
}

// ---------- 目录树右键菜单 ----------
function onTreeCtx(e, node) {
  suppressHoverPreview()
  const file = { file_id: node.file_id || node.id, name: node.name, isDir: true }
  const isRoot = file.file_id === rootKey.value
  const items = [
    { icon: 'folder', label: '打开', action: 'treeopen' },
    { icon: 'refresh', label: '刷新', action: 'treerefresh' },
    { sep: true },
    caps.value.createShare && { icon: 'share', label: '分享', action: 'share' },
    { icon: 'star', label: isFav(file) ? '移出收藏' : '加入收藏', action: 'fav' },
    { sep: true },
    !isRoot && caps.value.rename && { icon: 'pencil', label: '重命名', action: 'rename' },
    !isRoot && caps.value.recycleBin && { icon: 'trash', label: '移入回收站', danger: true, action: 'trash' },
    !isRoot && !caps.value.recycleBin && caps.value.permanentDelete && mode.value === 'list' && { icon: 'trash', label: '彻底删除文件夹', danger: true, action: 'tree-delete' },
    { icon: 'info', label: '属性', action: 'detail' },
  ].filter(Boolean)
  menu.value = { x: e.clientX, y: e.clientY, file, files: [file], items }
}

// ---------- 文件夹悬停预览 ----------
const hoverPreview = shallowRef(null)
let hoverTimer = null
let hoverSuppressUntil = 0 // 点击交互后的抑制期：展开/收起动画期间不弹预览

function suppressHoverPreview(ms = 700) {
  hoverSuppressUntil = Date.now() + ms
  dismissHoverPreview()
}

function dismissHoverPreview() {
  clearTimeout(hoverTimer)
  hoverPreview.value = null
}

function onTreeEnter(e, node) {
  if (!getPrefs().hoverPreview) return
  if (Date.now() < hoverSuppressUntil) return
  dismissHoverPreview()
  const id = node.file_id || node.id
  const targetEl = e.currentTarget
  if (!targetEl) return
  hoverTimer = setTimeout(async () => {
    if (!targetEl.isConnected || !pageActive) return
    const rect = targetEl.getBoundingClientRect()
    const zoom = document.body.currentCSSZoom || 1
    const x = Math.max(8, Math.min(rect.right / zoom + 8, window.innerWidth / zoom - 278))
    const y = Math.max(8, Math.min(rect.top / zoom, window.innerHeight / zoom - 300))
    const preview = { name: node.name, node, x, y, items: [], loading: true }
    hoverPreview.value = preview
    try {
      const list = await listDirectorySnapshot(id, { silent: true, previewOnly: true })
      if (hoverPreview.value === preview) hoverPreview.value = { ...preview, items: list.slice(0, 8), loading: false }
    } catch {
      if (hoverPreview.value === preview) hoverPreview.value = { ...preview, loading: false, failed: true }
    }
  }, 450)
}

function onTreeLeave() {
  clearTimeout(hoverTimer)
  hoverTimer = setTimeout(() => { hoverPreview.value = null }, 200)
}

function onPreviewEnter() { clearTimeout(hoverTimer) }
function onPreviewLeave() { dismissHoverPreview() }

function openPreviewItem(f) {
  const previewParent = hoverPreview.value?.node
  dismissHoverPreview()
  if (f?.isDir) {
    if (previewParent?.file_id) {
      treeParents.value[f.file_id] = previewParent.file_id
      treeNames.value[f.file_id] = f.name
    }
    selectTreeNode(f)
    return
  }
  openFile(f)
}

// ---------- 快捷键 ----------
function onKey(e) {
  if (!props.keyboardActive || !pageActive || e.defaultPrevented || e.isComposing || e.keyCode === 229 || document.querySelector('[role="dialog"], .ctx-menu, .player-panel')) return
  const tag = (e.target.tagName || '').toLowerCase()
  if (tag === 'input' || tag === 'textarea' || tag === 'select' || e.target.isContentEditable) return
  if (!props.account || modal.value) return
  const toolbarButton = tag === 'button' && !!e.target.closest('.pan-file-toolbar')
  if (tag === 'button' && !(toolbarButton && (e.code === 'F5' || e.code === 'KeyF' || e.code === 'Escape'))) return
  const fileListFocused = !!listEl.value && e.target === listEl.value
  const shortcut = matchShortcut(e, 'pan')
  if (mode.value === 'trash' && hasIntegratedTrash.value && !['pan:refresh', 'pan:home', 'pan:search'].includes(shortcut?.id)) return
  if (shortcut) {
    switch (shortcut.id) {
      case 'pan:clear-selection':
        if (!selectedCount.value && !rangIsSelecting.value) return
        if (toolbarButton) clearToolbarSelection()
        else clearSelection()
        break
      case 'pan:select-all': selectAll(); break
      case 'pan:copy': if (mode.value !== 'list' || !selected.value.length) return; copyToFileClipboard(false); break
      case 'pan:cut': if (mode.value !== 'list' || !selected.value.length) return; copyToFileClipboard(true); break
      case 'pan:paste': if (mode.value !== 'list' || !fileClipboard.value) return; pasteFiles(e.metaKey && e.altKey); break
      case 'pan:refresh': refreshFromToolbar(); break
      case 'pan:up': if (mode.value !== 'list' || !pathStack.value.length) return; goUp(); break
      case 'pan:search': if (!caps.value.search) return; enterSearch(); break
      case 'pan:new-folder': if (mode.value !== 'list' || !caps.value.createFolder) return; openMkdirModal(); break
      case 'pan:upload': if (!caps.value.upload || mode.value !== 'list') return; pickUploadFiles(); break
      case 'pan:home': goHome(); break
      case 'pan:rename':
        if (mode.value === 'trash' || selected.value.length !== 1 || !caps.value.rename) return
        modalFile.value = selected.value[0]; inputText.value = selected.value[0].name; modal.value = 'rename'
        break
      case 'pan:delete':
        if (!selected.value.length || mode.value === 'trash') return
        if (caps.value.recycleBin) trashSelected()
        else if (caps.value.permanentDelete) confirmDeleteSelected()
        break
      case 'pan:share': if (mode.value === 'trash' || !selected.value.length || !caps.value.createShare) return; openShareModal(); break
      case 'pan:open':
        if (fileListFocused && focusedFileIndex.value >= 0) {
          if (focusedOptionId.value) onRowOpen(listShown.value[focusedFileIndex.value])
          else revealRow(focusedFileIndex.value)
        } else if (selectedCount.value === 1) {
          onRowOpen(selected.value[0])
        } else if (focusId.value) {
          const f = listShown.value[focusedFileIndex.value]
          if (f) onRowOpen(f)
        } else return
        break
      default: return
    }
    e.preventDefault()
    return
  }
  if (fileListFocused && !e.altKey && !e.ctrlKey && !e.metaKey && ['Home', 'End', 'PageUp', 'PageDown'].includes(e.code)) {
    const last = listShown.value.length - 1
    if (last < 0) return
    const grid = viewMode.value === 'grid'
    const pitch = grid ? gridRowPitch.value : LIST_ROW_PITCH
    const perRow = grid ? Math.max(1, gridColumnCount.value) : 1
    const step = Math.max(1, Math.floor(listEl.value.clientHeight / pitch)) * perRow
    const current = Math.max(0, focusedFileIndex.value)
    const next = e.code === 'Home' ? 0 : e.code === 'End' ? last
      : Math.max(0, Math.min(last, current + (e.code === 'PageUp' ? -step : step)))
    moveFileFocus(next, e.shiftKey)
    e.preventDefault()
  }
  else if (['ArrowDown', 'ArrowUp', 'ArrowLeft', 'ArrowRight'].includes(e.code)) {
    const list = listShown.value
    if (!list.length || (viewMode.value === 'columns' && ['ArrowLeft', 'ArrowRight'].includes(e.code))) return
    // 方向键只移动焦点；Space 选择，Enter 打开，保持桌面文件管理器习惯。
    const cur = focusedFileIndex.value
    const start = cur >= 0 ? cur : indexOfFile(selected.value.at(-1)?.file_id)
    const columns = viewMode.value === 'grid' ? Math.max(1, gridColumnCount.value) : 1
    const delta = e.code === 'ArrowDown' ? columns : e.code === 'ArrowUp' ? -columns : e.code === 'ArrowRight' ? 1 : -1
    const next = start < 0 ? (delta > 0 ? 0 : list.length - 1) : Math.max(0, Math.min(list.length - 1, start + delta))
    moveFileFocus(next, fileListFocused && e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey)
    e.preventDefault()
  }
  else if (e.code === 'Space' && focusId.value) {
    const f = listShown.value[focusedFileIndex.value]
    if (f) { toggleSel(f, { ctrlKey: true }); e.preventDefault() }
  }
}

watch([uid, did, rootKey], () => {
  revision = undefined
  cloudChanged.value = false
  startChangePolling()
  searchReturn.value = null
  trashGeneration++
  managedRecords.value = []
  managedError.value = ''
  trashQuery.value = ''
  trashChoice.value = null
  integratedTrashRecords.value = []
  enterpriseTrashSnapshot.value = null
  integratedTrashBusy.value = false
  integratedTrashError.value = ''
  restoreError.value = ''
  const a = props.account
  ++columnLoadSeq
  columnSnapshots.value = {}
  columnErrors.value = {}
  showDeletionHistory.value = false
  confirmDialog.value = null
  menu.value = null
  modal.value = null
  dismissHoverPreview()
  cancelDirectoryPrefetch()
  cacheEpoch++
  loadSeq++
  files.value = []
  displayedContentKey = ''
  focusId.value = ''
  selectionAnchorId.value = ''
  selected.value = []
  error.value = ''
  staleError.value = ''
  favorites.value = []
  favoritesLoaded.value = false
  favoriteLoadSeq++
  favoriteError.value = ''
  if (!a) { loading.value = false; return }
  tree.value = {}
  expanded.value = {}
  treeParents.value = {}
  treeNames.value = {}
  thumbErrors.clear()
  // 恢复该账号上次浏览位置；没有记录时回根目录
  const saved = (getPrefs().panLocations || {})[a.user_id + props.locationKey]
  if (saved?.dirId && saved.dirId !== rootKey.value && (!saved.driveId || saved.driveId === did.value) && (!saved.rootKey || saved.rootKey === rootKey.value)) {
    mode.value = 'list'
    keyword.value = ''
    submittedSearchQuery.value = ''
    selected.value = []
    dirId.value = saved.dirId
    pathStack.value = Array.isArray(saved.pathStack) ? saved.pathStack : []
    treeSelected.value = saved.treeSelected || ''
    expanded.value = {}
    for (const id of saved.expanded || []) expanded.value[id] = true
    expanded.value[rootKey.value] = true
    // 预载展开节点的子目录，让树直接呈现上次的展开形态
    for (const id of Object.keys(expanded.value).slice(0, TREE_PREFETCH_LIMIT)) if (!tree.value[id]) expandTree(id, '', { silent: true })
    load(saved.dirId, { silent: true })
  } else {
    goHome({ silent: true })
    expanded.value[rootKey.value] = true
  }
  loadFavorites()
}, { immediate: true })

async function onDropUpload(paths) {
  if (!props.account || mode.value !== 'list' || !caps.value.upload) return
  if (paths?.length) await enqueueUpload(paths, uploadDestination(), `已加入上传队列（${paths.length} 项）`)
}

function openMkdirModal() {
  if (!props.account || mode.value !== 'list' || !caps.value.createFolder) {
    emit('toast', '当前位置不支持新建文件夹', 'warn')
    return
  }
  inputText.value = ''
  modal.value = 'mkdir'
}

function openUploadModal() {
  if (!props.account || mode.value !== 'list' || !caps.value.upload) {
    emit('toast', '当前位置不支持上传文件', 'warn')
    return
  }
  pickUploadFiles()
}

function snapshot() {
  return { account: props.account, dirId: dirId.value, path: crumbs.value, files: [...selected.value], allFiles: listShown.value, mode: mode.value }
}
function startCloudDrag(event, file) {
  if (!props.cloudDragEnabled || mode.value !== 'list' || !file.file_id) { event.preventDefault(); return }
  if (!isSel(file)) selected.value = [file]
  emit('cloud-drag-start', snapshot(), event)
}
function dropCloudFiles(event, file = null) {
  if (!props.cloudDragActive) return
  event.preventDefault()
  event.stopPropagation()
  emit('cloud-drop', file?.isDir ? file : null)
}

async function invalidateDirectories(user, drive, ids = []) {
  const prefix = [providerOf(user), user, drive].map(cacheKeyPart).join('|') + '|'
  for (const key of dirCache.keys()) if (key.startsWith(prefix)) dirCache.delete(key)
  const active = user === uid.value && drive === did.value
  if (active) {
    cacheEpoch++
    columnLoadSeq++
    columnSnapshots.value = {}
    columnErrors.value = {}
    cancelDirectoryPrefetch()
    tree.value = {}
    treeParents.value = {}
    treeNames.value = {}
  }
  const directories = new Set([...ids, ...(active ? [dirId.value] : [])])
  await Promise.all([...directories].filter(Boolean).map(id => {
    const key = dirCacheKey(user, drive, 'list', id, '')
    return queueCacheWrite(key, () => DeleteDirectoryCache(key)).catch(() => {})
  }))
  if (active && user === uid.value && drive === did.value) return refresh()
}

defineExpose({
  snapshot,
  invalidateDirectories,
  navigate: async location => {
    searchReturn.value = null
    mode.value = 'list'; selected.value = []; keyword.value = ''; submittedSearchQuery.value = ''
    dirId.value = location.dirId || rootKey.value
    pathStack.value = Array.isArray(location.path) ? location.path.map(part => ({ id: part.id, name: part.name })) : dirId.value === rootKey.value ? [] : [{ id: dirId.value, name: location.name || '目录' }]
    await load(dirId.value)
    if (error.value) throw new Error(error.value)
    if (location.fileId && !location.isDir) {
      const file = files.value.find(entry => entry.file_id === location.fileId)
      if (!file) throw new Error('文件已移动或删除，无法打开')
      await openFile(file)
    } else if (location.file && !location.file.isDir) selected.value = files.value.filter(f => f.file_id === location.file.file_id)
  },
  navigateHistory,
  refresh,
  openMkdirModal,
  openUploadModal,
  clearCache: () => {
    cancelDirectoryPrefetch()
    cacheEpoch++
    loadSeq++
    columnLoadSeq++
    columnSnapshots.value = {}
    columnErrors.value = {}
    dirCache.clear()
    tree.value = {}
    expanded.value = {}
    treeParents.value = {}
    if (props.account) return refresh()
  },
})

let observedListEl = null
function restoreScrollForKey(el, nextKey) {
  listScrollKey = el ? nextKey : ''
  restoringListScroll = Boolean(el)
  if (!el) return
  const scrollTop = scrollMemory.get(listScrollKey) || 0
  updateVirtualMetrics(el)
  virtualScrollTop.value = scrollTop
  nextTick(() => {
    if (listEl.value !== el) return
    el.scrollTop = scrollTop
    virtualScrollTop.value = el.scrollTop
    restoringListScroll = false
  })
}

watch([listEl, () => currentScrollKey()], ([el, nextKey]) => {
  if (el !== observedListEl) {
    listResizeObserver?.disconnect()
    listResizeObserver = null
    observedListEl = el
    if (el && typeof ResizeObserver !== 'undefined') {
      listResizeObserver = new ResizeObserver(() => {
        if (typeof requestAnimationFrame !== 'function') {
          updateVirtualMetrics(el)
          return
        }
        if (listResizeFrame) return
        listResizeFrame = requestAnimationFrame(() => {
          listResizeFrame = 0
          updateVirtualMetrics(el)
        })
      })
      listResizeObserver.observe(el)
    }
  }
  restoreScrollForKey(el, nextKey)
}, { flush: 'post' })
watch([listShown, viewMode], () => nextTick(() => updateVirtualMetrics()), { flush: 'post' })

let pageWasDeactivated = false
let dirtyDirectory = false
let dirtyFavorites = false
let stopPreviewSaved
let stopFavoritesChanged
let stopClipboardMigration
let stopCacheCleared
let stopUploadCompleted
let uploadRefreshTimer = null
function activatePage() {
  if (pageActive) return
  pageActive = true
  startChangePolling()
  window.addEventListener('keydown', onKey)
  window.addEventListener('mousemove', sideMove)
  window.addEventListener('mouseup', sideUp)
  if (pageWasDeactivated && props.account) {
    pageWasDeactivated = false
    if (dirtyDirectory) {
      dirtyDirectory = false
      refresh()
    } else if (!getCachedDir(dirCacheKey(uid.value, did.value, mode.value, dirId.value, mode.value === 'search' ? submittedSearchQuery.value : ''))) {
      load(dirId.value)
    }
    if (dirtyFavorites || !favoritesLoaded.value) {
      dirtyFavorites = false
      loadFavorites()
    }
  }
}
function deactivatePage() {
  stopChangePolling()
  cancelDirectoryPrefetch()
  pageWasDeactivated = true
  pageActive = false
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('mousemove', sideMove)
  window.removeEventListener('mouseup', sideUp)
  sideUp()
  clearTimeout(hoverTimer)
  hoverPreview.value = null
  menu.value = null
}
onActivated(activatePage)
onDeactivated(deactivatePage)
onMounted(() => {
  stopClipboardMigration = onEvent('migrate:progress', clipboardMigrationEvent)
  stopFavoritesChanged = onEvent('favorites:changed', (event) => {
    if (running || event?.user_id !== uid.value || event?.drive_id !== did.value) return
    if (!pageActive) { dirtyFavorites = true; return }
    loadFavorites()
  })
  stopPreviewSaved = onEvent('preview:saved', (user, drive) => {
    if (user !== uid.value || drive !== did.value) return
    if (!pageActive) { dirtyDirectory = true; return }
    refresh()
  })
  stopCacheCleared = onEvent('cache:cleared', () => {
    cacheEpoch++
    dirCache.clear()
    dirCacheFileCount = 0
    thumbErrors.clear()
    columnSnapshots.value = {}
    columnErrors.value = {}
    if (!pageActive) { dirtyDirectory = true; return }
    if (props.account) refresh()
  })
  stopUploadCompleted = onEvent('transfer:event', (ev) => {
    if (ev?.kind !== 'upload' || ev?.task?.status !== 'completed') return
    if (mode.value !== 'list' || !uid.value) return
    clearTimeout(uploadRefreshTimer)
    uploadRefreshTimer = setTimeout(() => {
      if (viewDisposed || !uid.value || mode.value !== 'list') return
      if (!pageActive) { dirtyDirectory = true; return }
      void invalidateDirCache(uid.value, did.value, 'list', dirId.value).then(() => refresh())
    }, 350)
  })
  activatePage()
})
onBeforeUnmount(() => {
  viewDisposed = true
  migrationPreviewSeq++
  ++columnLoadSeq
  cacheEpoch++
  cancelDirectoryPrefetch()
  clearTimeout(locSaveTimer)
  clearTimeout(postMutateRecheckTimer)
  clearTimeout(uploadRefreshTimer)
  colUp()
  stopPreviewSaved?.()
  stopFavoritesChanged?.()
  stopClipboardMigration?.()
  stopCacheCleared?.()
  stopUploadCompleted?.()
  deactivatePage()
  clearTimeout(hoverTimer)
  if (listResizeFrame) cancelAnimationFrame(listResizeFrame)
  listResizeFrame = 0
  listResizeObserver?.disconnect()
})
</script>

<template>
  <div class="page">
    <!-- 无账号空态 -->
    <div v-if="!account" class="workspace-empty-state" style="flex:1">
      <UiIcon name="drive" :size="40" />
      <span class="wes-title">登录后查看文件</span>
      <button class="btn primary sm" @click="emit('go', 'login')">登录网盘账号</button>
    </div>

    <template v-else>
      <div class="pan-split">
        <!-- 左侧：快捷入口 + 收藏 + 目录树 -->
        <div class="pan-left" :style="{ width: sideWidth + 'px' }" role="tree" aria-label="网盘目录" @keydown="onTreeNavigation" @scroll.passive="dismissHoverPreview">
          <div class="pan-left-section" aria-hidden="true">快速访问</div>
          <template v-if="recentEnabled && accountRecentItems.length">
            <div class="tree-node" role="treeitem" :aria-selected="false" :aria-expanded="recentExpanded" tabindex="-1" @click="recentExpanded = !recentExpanded">
              <span class="tn-arrow" :class="{ open: recentExpanded }" aria-hidden="true"><UiIcon name="chevron-right" :size="12" /></span>
              <UiIcon name="clock" :size="14" /><span class="tn-label">最近使用</span>
              <span class="tn-count">{{ accountRecentItems.length }}</span>
            </div>
            <Transition name="tree-expand">
              <div v-if="recentExpanded" class="tree-children" role="group">
                <div class="tree-clip">
                  <div
                    v-for="item in accountRecentItems" :key="item.fileId"
                    class="tree-node tree-recent-item"
                    role="treeitem"
                    aria-selected="false"
                    tabindex="-1"
                    :title="item.name"
                    @click="openRecentEntry(item)"
                  >
                    <span class="tn-arrow" aria-hidden="true"></span>
                    <UiIcon :name="item.isDir ? 'folder' : iconOf(item)" :size="14" :class="item.isDir ? '' : 'ft-' + iconOf(item)" />
                    <span class="tn-label">{{ item.name }}</span>
                    <button type="button" class="tn-remove" title="移出最近使用" :aria-label="`移出 ${item.name}`" @click.stop="removeRecentItem(item)">
                      <UiIcon name="close" :size="11" />
                    </button>
                  </div>
                </div>
              </div>
            </Transition>
          </template>
          <div class="tree-node" :class="{ active: mode === 'favorite' }" role="treeitem" :aria-selected="mode === 'favorite'" :aria-expanded="favExpanded" :tabindex="mode === 'favorite' ? 0 : -1" @click="showFavorites">
            <span class="tn-arrow" :class="{ open: favExpanded }" aria-hidden="true" @click.stop="favExpanded = !favExpanded"><UiIcon v-if="favorites.length" name="chevron-right" :size="12" /></span>
            <UiIcon name="star" :size="14" /><span class="tn-label">收藏</span>
            <span class="tn-count" v-if="favorites.length">{{ favorites.length }}</span>
          </div>
          <Transition name="tree-expand">
            <div v-if="favExpanded" class="tree-children" role="group">
              <div class="tree-clip">
                <div
                  v-for="f in favorites" :key="f.file_id"
                  class="tree-node"
                  role="treeitem"
                  aria-selected="false"
                  tabindex="-1"
                  :title="`${f.name} · ${f.source === 'cloud' ? '云端收藏' : '本地收藏'}`"
                  @click="openFav(f)"
                >
                  <span class="tn-arrow" aria-hidden="true"></span><UiIcon :name="f.isDir ? 'folder' : iconOf(f)" :size="14" :class="f.isDir ? '' : 'ft-' + iconOf(f)" /><span class="tn-label">{{ f.name }}</span>
                </div>
                <div v-if="favoriteError" class="tree-load-error" role="alert">
                  <span :title="favoriteError">收藏加载失败：{{ favoriteError }}</span>
                  <button type="button" @click.stop="loadFavorites">重试</button>
                </div>
                <div v-else-if="!favorites.length" class="tree-empty">暂无收藏</div>
              </div>
            </div>
          </Transition>
          <div
            v-if="hasAnyTrashEntry"
            class="tree-node"
            :class="{ active: mode === 'trash' }"
            role="treeitem"
            :aria-selected="mode === 'trash'"
            :tabindex="mode === 'trash' ? 0 : -1"
            @click="showTrash"
          ><span class="tn-arrow" aria-hidden="true"></span><UiIcon name="trash" :size="15" /><span class="tn-label">回收站</span></div>
          <div class="pan-left-divider" aria-hidden="true"></div>
          <div class="pan-left-section" aria-hidden="true">目录</div>
          <div
            class="tree-node"
            :class="{ active: mode === 'list' && treeSelected === rootKey }"
            role="treeitem"
            :aria-selected="mode === 'list' && treeSelected === rootKey"
            :aria-expanded="!!expanded[rootKey]"
            :tabindex="mode === 'list' && treeSelected === rootKey ? 0 : -1"
            @click="goHome"
            @contextmenu.prevent="onTreeCtx($event, { id: rootKey, name: rootTitle })"
          >
            <span class="tn-arrow" :class="{ open: expanded[rootKey] }" aria-hidden="true" @click.stop="toggleTree(rootKey, rootTitle)"><UiIcon name="chevron-right" :size="12" /></span>
            <UiIcon name="cloud" :size="14" /><span class="tn-label">{{ rootTitle }}</span>
          </div>
          <Transition name="tree-expand">
            <div v-if="expanded[rootKey]" class="tree-children" role="group">
              <div class="tree-clip">
                <TreeNode
                  v-for="d in treeChildren(rootKey)" :key="d.file_id"
                  :node="d"
                  :tree="tree"
                  :expanded="expanded"
                  :selected-id="mode === 'list' ? treeSelected : ''"
                  @toggle="toggleTree"
                  @select="selectTreeNode"
                  @ctx="onTreeCtx"
                  @enter="onTreeEnter"
                  @leave="onTreeLeave"
                />
              </div>
            </div>
          </Transition>

        </div>
        <!-- 侧边栏拖拽手柄 -->
        <div
          class="pan-resizer"
          :class="{ resizing: isSideResizing }"
          role="separator"
          aria-label="调整目录侧栏宽度"
          aria-orientation="vertical"
          :aria-valuenow="sideWidth"
          aria-valuemin="180"
          aria-valuemax="420"
          tabindex="0"
          title="拖拽调整宽度；方向键微调，Home 还原"
          @mousedown="sideDown"
          @keydown="onSideKey"
          @dblclick="sideWidth = 220; setPref('sideWidth', 220)"
        ></div>

        <!-- 右侧文件区（支持桌面文件拖拽上传） -->
        <DragDropZone class="pan-right pan-file-region" :disabled="mode !== 'list' || !caps.upload" @drop-files="onDropUpload" @drop="dropCloudFiles($event)">
          <!-- 面包屑路径条 -->
          <nav class="pathbar" aria-label="当前位置">
            <div class="pathbar-crumbs">
              <template v-if="mode === 'list'">
                <button v-if="searchReturn" type="button" class="crumb" title="返回搜索结果" @click="returnToSearch">搜索结果</button>
                <span v-if="searchReturn && !searchReturn.partial" aria-hidden="true">›</span>
                <template v-for="(c, i) in crumbs" :key="c.id + i">
                  <span v-if="i" class="crumb-sep" aria-hidden="true">/</span>
                  <button v-if="i || !searchReturn?.partial" type="button" class="crumb" :aria-current="i === crumbs.length - 1 ? 'location' : undefined" @click="goCrumb(i)">{{ c.name }}</button>
                </template>
              </template>
              <template v-else>
                <button type="button" class="crumb" @click="goHome">{{ rootTitle }}</button><span class="crumb-sep" aria-hidden="true">/</span><span class="crumb" aria-current="location">{{ modeTitle }}</span>
              </template>
            </div>
            <button v-if="mode === 'list' && !searchReturn?.partial" type="button" class="pathbar-copy" title="复制当前路径" aria-label="复制当前路径" @click="copyCurrentPath">
              <UiIcon name="copy" :size="13" />
            </button>
          </nav>

          <!-- 现代规整工具栏：同类操作成组分段，文案等长对齐，左右逻辑分区 -->
          <div v-if="!(mode === 'trash' && hasIntegratedTrash)" class="toppanbtns pan-file-toolbar" role="group" aria-label="文件操作" :class="{ 'has-selection': selectedCount }">
            <!-- 固定锚点：批量选择胶囊（未选中与选中复用同一节点，无跳动） -->
            <div v-if="!(mode === 'trash' && hasIntegratedTrash) && (selectedCount || listShown.length)" ref="selectionTools" class="toppanbtn sel-mgmt">
              <div class="tbtn-group">
                <DropdownBtn :label="selectedCount ? `已选 ${selectedCount} 项` : rangIsSelecting ? '区间选择' : '选择'" icon="check" :items="selectionMenuItems" :class="{ 'selection-active': selectedCount || rangIsSelecting }" title="选择" @select="onSelectionPick" />
                <button v-if="selectedCount" type="button" class="tbtn icon" title="取消选择" aria-label="取消选择" @click="clearToolbarSelection"><UiIcon name="close" :size="14" /></button>
              </div>
            </div>
            <span v-if="!(mode === 'trash' && hasIntegratedTrash) && (selectedCount || listShown.length) && (selectedCount || (mode === 'list' && (caps.createFolder || caps.upload || fileClipboard)))" class="toolbar-sep" aria-hidden="true"></span>

            <!-- 未选中态：主操作（上传 / 传目录+新建） + 右侧工具区（刷新/搜索/离线 | 排序 | 视图） -->
            <template v-if="!selectedCount">
              <div class="toppanbtn pan-directory-actions" v-if="mode === 'list' && (caps.createFolder || caps.upload || fileClipboard)">
                <button v-if="caps.upload" class="tbtn primary" title="上传文件 (Ctrl+U)" aria-label="上传文件" @click="pickUploadFiles"><UiIcon name="upload" :size="15" /><span class="pan-compact-label">上传</span></button>
                <div v-if="caps.upload || caps.createFolder" class="tbtn-group">
                  <button v-if="caps.upload" class="tbtn" title="上传文件夹" aria-label="上传文件夹" @click="pickUploadFolder"><UiIcon name="folder-plus" :size="15" /><span class="pan-compact-label">传目录</span></button>
                  <button v-if="caps.createFolder" class="tbtn" title="新建文件夹 (Ctrl+Shift+N)" aria-label="新建文件夹" @click="openMkdirModal"><UiIcon name="plus" :size="15" /><span class="pan-compact-label">新建</span></button>
                </div>
                <div v-if="fileClipboard" class="tbtn-group">
                  <button class="tbtn" :disabled="clipboardBusy || !!fileClipboard.jobId" title="粘贴到当前目录 (Ctrl/⌘+V)" @click="pasteFiles()"><UiIcon name="copy" :size="15" />粘贴 {{ fileClipboard.files.length }}</button>
                  <button class="tbtn icon" :disabled="clipboardBusy" title="清空剪贴板" @click="clearFileClipboard"><UiIcon name="close" :size="14" /></button>
                </div>
              </div>

              <div class="toppanbtn pan-view-tools">
                <div class="pan-search-tools" :class="{ 'is-searching': mode === 'search' && caps.search }">
                  <form v-if="mode === 'search' && caps.search" class="search-quick-wrap" @submit.prevent="goSearch()">
                    <button type="submit" class="pan-search-submit" :disabled="!keyword.trim()" title="搜索" aria-label="搜索"><UiIcon name="search" :size="14" /></button>
                    <input
                      :id="'pan-search-' + locationKey"
                      class="search-quick"
                      v-model="keyword"
                      aria-label="搜索当前网盘文件"
                      placeholder="当前盘在线搜索 (Enter)"
                      @keydown="onSearchKey"
                    />
                    <button type="button" class="sq-clear" title="退出搜索" aria-label="退出搜索" @click="exitToolbarSearch"><UiIcon name="close" :size="13" /></button>
                  </form>
                  <div class="tbtn-group icon-group">
                    <button v-if="mode === 'list' && hasIntegratedTrash" type="button" class="tbtn icon" title="打开回收站" aria-label="打开回收站" @click="showTrash"><UiIcon name="trash" :size="15" /></button>
                    <button class="tbtn icon pan-refresh" :aria-disabled="refreshBusy" :aria-busy="refreshBusy" title="刷新 (F5)" aria-label="刷新" @click="refreshFromToolbar"><UiIcon name="refresh" :size="15" /></button>
                    <button v-if="caps.search && mode !== 'search'" ref="searchButton" class="tbtn icon" title="当前盘在线搜索 (Ctrl/⌘+F)" aria-label="当前盘在线搜索" @click="enterSearch"><UiIcon name="search" :size="15" /></button>
                    <button v-if="caps.offlineDownload && mode === 'list'" class="tbtn icon" title="云离线下载" aria-label="云离线下载" @click="inputText = ''; modal = 'offline'"><UiIcon name="cloud-down" :size="15" /></button>
                  </div>
                </div>
                <template v-if="!(mode === 'trash' && hasIntegratedTrash)">
                  <span class="toolbar-sep" aria-hidden="true"></span>
                  <DropdownBtn :label="sortLabel" :aria-label="`排序方式：${sortLabel}`" :icon="sortAsc ? 'sort-asc' : 'sort-desc'" :items="sortMenuItems" title="排序方式" class="pan-sort" @select="onSortPick" />
                  <div class="view-switch" role="group" aria-label="文件视图" :style="{ '--pan-view-index': viewModeIndex }">
                    <button v-for="option in viewModes" :key="option.id" type="button" class="vs-btn" :class="{ on: viewMode === option.id }" :aria-pressed="viewMode === option.id" :title="option.label" :aria-label="option.label" @click="setViewMode(option.id)"><UiIcon :name="option.icon" :size="15" /></button>
                  </div>
                </template>
              </div>
            </template>

            <!-- 选中态：下载主钮 + 平铺操作胶囊 + 删除 + 更多 -->
            <template v-else>
              <div class="toppanbtn pan-selection-actions" v-if="mode !== 'trash'">
                <button v-if="exportSelection" class="tbtn primary" @click="openExport(selected[0])"><UiIcon name="download" :size="15" />导出为…</button>
                <button v-else-if="caps.download" class="tbtn primary" @click="doDownload()"><UiIcon name="download" :size="15" />下载</button>
                <div class="tbtn-group">
                  <button v-if="!dual && caps.createShare" class="tbtn" title="分享 (Ctrl+Shift+S)" @click="openShareModal"><UiIcon name="share" :size="15" />分享</button>
                  <button v-if="!dual && caps.rename" class="tbtn" :title="selectedCount === 1 ? '重命名 (F2)' : '批量重命名'" @click="openRenameSelected"><UiIcon name="pencil" :size="15" />重命名</button>
                  <button v-if="caps.move" class="tbtn" title="移动到" @click="modalFile = [...selected]; modal = 'movedir'"><UiIcon name="move" :size="15" />移动</button>
                  <button v-if="supportsCopy()" class="tbtn" title="复制到" @click="modalFile = [...selected]; modal = 'copydir'"><UiIcon name="copy" :size="15" />复制</button>
                  <button v-if="!dual" class="tbtn" :title="allSelectedFav ? '移出收藏' : '加入收藏'" @click="toggleFav(selected[0])"><UiIcon name="star" :size="15" />{{ allSelectedFav ? '取藏' : '收藏' }}</button>
                  <button v-if="!dual && canMigrate" class="tbtn" title="迁移到其他网盘" @click="openMigrateSelected"><UiIcon name="migrate" :size="15" />迁移</button>
                </div>
                <button v-if="caps.recycleBin" class="tbtn danger" title="移入回收站 (Delete)" @click="trashSelected"><UiIcon name="trash" :size="15" />删除</button>
                <button v-else-if="caps.permanentDelete" class="tbtn danger" title="彻底删除 (Delete)" @click="confirmDeleteSelected"><UiIcon name="trash" :size="15" />删除</button>
                <DropdownBtn label="更多" icon="more-horizontal" :items="getSelectedMoreItems" title="更多" @select="onSelectedMorePick" />
              </div>
              <div class="toppanbtn pan-selection-actions" v-else-if="!hasIntegratedTrash">
                <button v-if="caps.trashRestore" class="tbtn primary" @click="run(() => restore(uid, did, selIds()), '已还原', { removeIds: selIds(), extraModes: ['list'] })"><UiIcon name="restore" :size="15" />还原</button>
                <button v-if="caps.permanentDelete" class="tbtn danger" @click="confirmDeleteSelected"><UiIcon name="x-circle" :size="15" />彻底删除</button>
              </div>
            </template>
          </div>

          <!-- 集成回收站视图（OneDrive 个人/企业、阿里云盘 OpenAPI 等无完整云回收站列表的网盘） -->
          <div v-if="mode === 'trash' && hasIntegratedTrash" class="integrated-trash-view">
            <div class="it-banner">
              <div class="it-banner-info">
                <UiIcon name="trash" :size="18" />
                <div>
                  <strong>回收站 · {{ meta.label || '当前网盘' }}</strong>
                  <p>
                    <template v-if="isEnterpriseOneDrive">可主动读取企业站点一级回收站。二级回收站和网盘原生还原请前往官网。</template>
                    <template v-else-if="caps.trashRestore">支持原地还原。可核对本次运行期间最近收到的 20 条删除通知，包括其他设备的操作。完整历史请前往官网。</template>
                    <template v-else>可还原通过本机移入 Mnemo 回收站的文件。网盘原生回收站请在官网管理。</template>
                  </p>
                </div>
              </div>
              <div class="it-banner-actions">
                <input v-model="trashQuery" class="input it-search" type="search" aria-label="按名称筛选回收站" placeholder="按名称筛选" />
                <button type="button" class="tbtn" :disabled="integratedTrashBusy" @click="loadIntegratedTrash"><UiIcon name="refresh" :size="14" />刷新</button>
                <button v-if="caps.trashRestore && caps.changeNotice" type="button" class="tbtn" :disabled="integratedTrashBusy" @click="checkRecentDeletes">核对云端删除</button>
                <button v-if="isEnterpriseOneDrive" type="button" class="tbtn primary" :disabled="integratedTrashBusy" @click="loadEnterpriseTrashPreview"><UiIcon name="cloud" :size="14" />读取企业一级回收站</button>
                <button v-if="caps.trashWebUrl" type="button" class="tbtn" @click="openTrashWebsite"><UiIcon name="external" :size="14" />官网回收站</button>
                <button v-if="caps.localDeletionHistory" type="button" class="tbtn danger" :disabled="integratedTrashBusy || !integratedTrashRecords.length" @click="confirmClearIntegratedTrash"><UiIcon name="trash" :size="14" />清除本机历史</button>
              </div>
            </div>

            <div v-if="restoreError" class="directory-stale" role="alert">
              <span>{{ restoreError }}</span>
              <button type="button" @click="restoreError = ''">关闭</button>
            </div>
            <div v-if="integratedTrashError" class="directory-stale" role="alert">
              <UiIcon name="warning" :size="14" />
              <span>{{ integratedTrashError }}</span>
            </div>

            <div class="it-content">
              <section v-if="caps.managedTrash" class="it-section">
                <div class="it-section-head">
                  <h3>Mnemo 回收站</h3>
                  <span class="it-section-cnt">{{ visibleManaged.length }} 项</span>
                </div>
                <p class="it-scope-hint">文件存放在网盘根目录的专用文件夹中，继续占用空间。原位置由本机记录。</p>
                <div v-if="managedError" role="alert" class="directory-stale">{{ managedError }}</div>
                <div v-else-if="integratedTrashBusy && !managedRecords.length" class="it-empty">正在核对文件…</div>
                <div v-else-if="!visibleManaged.length" class="it-empty">{{ trashQuery.trim() ? '没有匹配的项目' : '删除文件时选择「Mnemo 回收站」，即可在这里还原。' }}</div>
                <div v-else class="it-list">
                  <div v-for="record in visibleManaged" :key="record.fileId" class="it-row">
                    <div class="it-row-icon"><UiIcon :name="record.isDir ? 'folder' : iconOf(record)" :size="18" /></div>
                    <div class="it-row-main">
                      <div class="it-row-name" :title="record.name">{{ record.name }}</div>
                      <div class="it-row-meta">
                        {{ formatTime(record.deletedAt) }} · {{ record.isDir ? '文件夹' : formatBytes(record.size) }} · 原位置 {{ record.parentName }}
                      </div>
                      <div v-if="record.status !== 'stored'" class="it-row-meta">云端位置待核对，请检查「{{ record.binName }}」和原目录。</div>
                    </div>
                    <div class="it-row-actions">
                      <button class="tbtn primary" type="button" :disabled="integratedTrashBusy" @click="actOnManaged(record, 'restore')">
                        <UiIcon name="restore" :size="14" />{{ record.status === 'stored' ? '原地还原' : '核对并还原' }}
                      </button>
                      <button v-if="record.status === 'stored'" class="tbtn" type="button" :disabled="integratedTrashBusy" @click="discardManaged(record)">移入网盘回收站</button>
                    </div>
                  </div>
                </div>
              </section>
              <section class="it-section">
                <div class="it-section-head">
                  <h3>网盘原生回收站 · 本机删除记录</h3>
                  <span class="it-section-cnt">{{ visibleNative.length }} 项</span>
                </div>
                <div v-if="integratedTrashBusy && !integratedTrashRecords.length" class="it-empty">正在读取删除记录…</div>
                <div v-else-if="integratedTrashError && !integratedTrashRecords.length" class="it-empty">请刷新重试</div>
                <div v-else-if="!visibleNative.length && trashQuery.trim()" class="it-empty">没有匹配的项目</div>
                <div v-else-if="!integratedTrashRecords.length" class="workspace-empty-state">
                  <UiIcon name="trash" :size="36" />
                  <span class="wes-title">暂无本机删除记录</span>
                  <span class="wes-desc">在 Mnemo 中移入回收站的文件会自动记录在此处；如需查看其他设备删除的文件，请点击上方「官网回收站」。</span>
                </div>
                <div v-else class="it-list">
                  <div v-for="record in visibleNative" :key="record.fileId" class="it-row">
                    <div class="it-row-icon" :class="'ft-' + iconOf({ name: record.name })">
                      <UiIcon :name="iconOf({ name: record.name })" :size="18" />
                    </div>
                    <div class="it-row-main">
                      <div class="it-row-name" :title="record.name">{{ record.name }}</div>
                      <div class="it-row-meta">{{ record.status === 'cloud_deleted' ? '核对时间 ' : '' }}{{ formatTime(record.deletedAt) }} · {{ record.isDir ? '文件夹' : formatBytes(record.size) }} · <span class="badge">{{ deletionStatusText(record.status) }}</span></div>
                    </div>
                    <div class="it-row-actions">
                      <button
                        v-if="caps.trashRestore && record.providerType === 'personal' && record.status !== 'restored'"
                        type="button"
                        class="tbtn primary"
                        :disabled="integratedTrashBusy"
                        @click="restoreIntegratedTrashRecord(record)"
                      >
                        <UiIcon name="restore" :size="14" />
                        {{ ['restore_pending', 'restore_unknown'].includes(record.status) ? '核对恢复' : '原地还原' }}
                      </button>
                    </div>
                  </div>
                </div>
              </section>

              <section v-if="enterpriseTrashSnapshot" class="it-section">
                <div class="it-section-head">
                  <h3>企业云端一级回收站</h3>
                  <span class="it-section-cnt">{{ visibleEnterprise.length }} 项</span>
                </div>
                <p class="it-scope-hint">{{ enterpriseTrashSnapshot.scope }}</p>
                <div v-if="!visibleEnterprise.length" class="it-empty">{{ trashQuery.trim() ? '没有匹配的项目' : '一级回收站为空' }}</div>
                <div v-else class="it-list">
                  <div v-for="item in visibleEnterprise" :key="item.siteId + item.id" class="it-row">
                    <div class="it-row-icon" :class="'ft-' + iconOf({ name: item.name })">
                      <UiIcon :name="iconOf({ name: item.name })" :size="18" />
                    </div>
                    <div class="it-row-main">
                      <div class="it-row-name" :title="item.name">{{ item.name }}</div>
                      <div class="it-row-meta">{{ item.location || '站点根目录' }} · {{ formatBytes(item.size) }} · {{ item.deletedAt }}</div>
                    </div>
                  </div>
                </div>
              </section>
            </div>
          </div>

          <template v-else>
          <div v-if="mode === 'search' && searchNotice" class="directory-stale" role="note" :title="searchNotice"><span>{{ searchNotice }}</span></div>
          <div v-if="cloudChanged && mode === 'list' && !staleError" class="directory-stale" role="status">
            <span>网盘有变化，当前目录可能已过期</span>
            <button type="button" :disabled="refreshBusy" @click="refreshFromToolbar">刷新目录</button>
            <button type="button" @click="cloudChanged = false">忽略</button>
          </div>
          <div v-if="staleError" class="directory-stale" role="status" :title="staleError">
            <UiIcon name="warning" :size="14" />
            <span>刷新失败，当前显示为本地缓存</span>
            <button type="button" :disabled="loading" @click="refresh">重试</button>
          </div>

          <div v-if="viewMode === 'list' && listShown.length && !error" class="file-list-head" :style="listColStyle">
            <div class="rangselect">
              <button
                type="button"
                class="btn-check"
                :class="{ on: allSelected }"
                :aria-label="allSelected ? '取消全选' : '全选文件'"
                :aria-pressed="allSelected"
                :title="allSelected ? '取消全选' : '全选 (Ctrl+A)'"
                @click="allSelected ? clearSelection() : selectAll()"
              ><UiIcon v-if="allSelected" name="check" :size="11" /></button>
            </div>
            <span class="fileicon" aria-hidden="true"></span>
            <button type="button" class="filename head-sort-btn" :class="{ active: sortKey === 'name' }" @click="sortKey === 'name' ? (sortAsc = !sortAsc) : (sortKey = 'name', sortAsc = true)"><span>名称</span><UiIcon v-if="sortKey === 'name'" :name="sortAsc ? 'chevron-up' : 'chevron-down'" :size="13" /></button>
            <span class="fstar-mark" aria-hidden="true"></span>
            <span class="col-resizer" :class="{ active: resizingCol === 'name-size' }" title="拖拽调整大小列宽，双击还原" @mousedown="colDown('name-size', $event)" @dblclick="resetColWidth('name-size')"></span>
            <button type="button" class="filesize head-sort-btn" :class="{ active: sortKey === 'size' }" @click="sortKey === 'size' ? (sortAsc = !sortAsc) : (sortKey = 'size', sortAsc = false)"><span>大小</span><UiIcon v-if="sortKey === 'size'" :name="sortAsc ? 'chevron-up' : 'chevron-down'" :size="13" /></button>
            <span class="col-resizer" :class="{ active: resizingCol === 'size-time' }" title="拖拽调整修改时间列宽，双击还原" @mousedown="colDown('size-time', $event)" @dblclick="resetColWidth('size-time')"></span>
            <button type="button" class="filetime head-sort-btn" :class="{ active: sortKey === 'time' }" @click="sortKey === 'time' ? (sortAsc = !sortAsc) : (sortKey = 'time', sortAsc = false)"><span>修改时间</span><UiIcon v-if="sortKey === 'time'" :name="sortAsc ? 'chevron-up' : 'chevron-down'" :size="13" /></button>
          </div>

          <!-- 骨架屏加载状态 -->
          <div v-if="loading && !listShown.length" :class="viewMode === 'list' ? 'skeleton-list' : viewMode === 'columns' ? 'skeleton-columns' : 'skeleton-grid'">
            <template v-if="viewMode === 'list'">
              <div v-for="i in 8" :key="i" class="skeleton-row">
                <div class="skeleton skeleton-icon"></div>
                <div class="skeleton skeleton-name" :style="{ width: (40 + (i * 7) % 35) + '%' }"></div>
                <div class="skeleton skeleton-size"></div>
                <div class="skeleton skeleton-date"></div>
              </div>
            </template>
            <template v-else-if="viewMode === 'columns'">
              <div v-for="col in 3" :key="col" class="skeleton-col">
                <div v-for="row in 7" :key="row" class="skeleton-row">
                  <div class="skeleton skeleton-icon"></div>
                  <div class="skeleton skeleton-name" :style="{ width: (45 + ((col * 11 + row * 9) % 40)) + '%' }"></div>
                </div>
              </div>
            </template>
            <template v-else>
              <div v-for="i in 10" :key="i" class="skeleton-card">
                <div class="skeleton skeleton-card-icon"></div>
                <div class="skeleton skeleton-card-text"></div>
                <div class="skeleton skeleton-card-sub"></div>
              </div>
            </template>
          </div>
          <div v-else-if="error" class="empty"><span class="empty-icon"><UiIcon name="warning" :size="30" /></span><span>{{ error }}</span><button class="btn sm" @click="refresh">重试</button><button v-if="mode === 'trash' && caps.trashWebUrl" class="btn sm" @click="openTrashWebsite">官网回收站</button></div>
          <div v-else-if="mode === 'favorite' && favoriteError && !favorites.length" class="empty"><span class="empty-icon"><UiIcon name="warning" :size="30" /></span><span>收藏加载失败：{{ favoriteError }}</span><button class="btn sm" @click="loadFavorites">重试</button></div>

          <FileColumns v-else-if="viewMode === 'columns'" :columns="browserColumns" :selected-ids="selSet" :focus-id="focusId" :focus-index="focusedFileIndex" :drag-enabled="cloudDragEnabled && mode === 'list'" @select="(index, file, event, navigate) => selectColumnFile(index, file, event, false, navigate)" @open="(index, file, event) => selectColumnFile(index, file, event, true)" @context="contextColumnFile" @clear="clearSelection" @retry="retryColumn" @drag-start="startCloudDrag" @drag-end="emit('cloud-drag-end')" @drop="dropCloudFiles" />

          <!-- 列表视图 -->
          <div
            v-else-if="viewMode === 'list'"
            ref="listEl"
            class="file-list"
            :style="listColStyle"
            role="listbox"
            aria-multiselectable="true"
            :aria-label="`${modeTitle}，共 ${listShown.length} 项`"
            :aria-activedescendant="focusedOptionId"
            tabindex="0"
            @focus="onListFocus"
            @click="onListBackgroundClick"
            @scroll.passive="onListScroll"
          >
            <div v-if="listVirtualized" aria-hidden="true" :style="{ height: listVirtualTop + 'px' }"></div>
            <div
              v-for="r in listVisibleRows"
              :id="`${fileOptionPrefix}-${r.index}`"
              :key="r.f.file_id"
              class="fileitem"
              role="option"
              :aria-posinset="r.index + 1"
              :aria-setsize="listShown.length"
              :aria-selected="r.selected"
              :draggable="cloudDragEnabled && mode === 'list'"
              @mousedown="listEl?.focus({ preventScroll: true })"
              @dragstart="startCloudDrag($event, r.f)"
              @dragend="emit('cloud-drag-end')"
              @drop="dropCloudFiles($event, r.f)"
              :class="{ selected: r.selected, focus: r.focused, 'anchor-node': r.anchor, 'clipboard-cut': r.cut }"
              @click="toggleSel(r.f, $event)"
              @dblclick="onRowOpen(r.f)"
              @contextmenu.prevent="onCtx($event, r.f)"
            >
              <div class="rangselect">
                <button type="button" class="btn-check" :class="{ on: r.selected }" :aria-label="r.selected ? `取消选择 ${r.f.name}` : `选择 ${r.f.name}`" :aria-pressed="r.selected" tabindex="-1" @click.stop="toggleSel(r.f, { ctrlKey: true })">
                  <UiIcon v-if="r.selected" name="check" :size="11" />
                </button>
              </div>
              <div class="fileicon" :class="'ft-' + r.icon">
                <FileThumbnail v-if="!r.f.isDir && r.f.thumbnail" :source="r.f.thumbnail" :icon="r.icon" :size="20" :failures="thumbErrors" @failed="markThumbError" />
                <UiIcon v-else :name="r.icon" :size="20" />
              </div>
              <div class="filename">
                <div :title="r.f.name">
                  <template v-if="r.parts">
                    <template v-for="(p, i) in r.parts" :key="i"><mark v-if="p.hit" class="hl">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template>
                  </template>
                  <template v-else>{{ r.f.name }}</template>
                </div>
              </div>
              <span class="fstar-mark" :class="{ 'is-empty': !r.fav }" :title="r.fav ? '已收藏' : ''"><UiIcon v-if="r.fav" name="star" :size="13" /></span>
              <div class="filesize">{{ r.sizeText }}</div>
              <div class="filetime">
                <span class="filedate">{{ r.timeParts.date }}</span>
                <span class="fileclock">{{ r.timeParts.clock }}</span>
              </div>
            </div>
            <div v-if="listVirtualized" aria-hidden="true" :style="{ height: listVirtualBottom + 'px' }"></div>
            <div v-if="!listShown.length" class="workspace-empty-state">
              <UiIcon :name="mode === 'trash' ? 'trash' : mode === 'search' ? 'search' : mode === 'favorite' ? 'star' : 'folder'" :size="36" />
              <span class="wes-title">{{ mode === 'trash' ? '回收站为空' : mode === 'search' ? '没有找到匹配文件' : mode === 'favorite' ? '暂无收藏' : '空目录' }}</span>
            </div>
          </div>

          <!-- 网格视图（旧版 griditem） -->
          <div
            v-else
            ref="listEl"
            class="file-list gridlist"
            :class="{ 'grid-virtual': gridVirtualized }"
            role="listbox"
            aria-multiselectable="true"
            :aria-label="`${modeTitle}，共 ${listShown.length} 项`"
            :aria-activedescendant="focusedOptionId"
            tabindex="0"
            @focus="onListFocus"
            @click="onListBackgroundClick"
            @scroll.passive="onListScroll"
          >
            <div v-if="gridVirtualTop > 0" aria-hidden="true" :style="{ gridColumn: '1 / -1', height: gridVirtualTop + 'px' }"></div>
            <div
              v-for="r in gridVisibleRows"
              :id="`${fileOptionPrefix}-${r.index}`"
              :key="r.f.file_id"
              class="griditem"
              role="option"
              :aria-posinset="r.index + 1"
              :aria-setsize="listShown.length"
              :aria-selected="r.selected"
              :draggable="cloudDragEnabled && mode === 'list'"
              @mousedown="listEl?.focus({ preventScroll: true })"
              @dragstart="startCloudDrag($event, r.f)"
              @dragend="emit('cloud-drag-end')"
              @drop="dropCloudFiles($event, r.f)"
              :class="{ selected: r.selected, focus: r.focused, 'anchor-node': r.anchor, 'clipboard-cut': r.cut }"
              @click="toggleSel(r.f, $event)"
              @dblclick="onRowOpen(r.f)"
              @contextmenu.prevent="onCtx($event, r.f)"
            >
              <span class="gsel">
                <button type="button" class="btn-check" :class="{ on: r.selected }" :aria-label="r.selected ? `取消选择 ${r.f.name}` : `选择 ${r.f.name}`" :aria-pressed="r.selected" tabindex="-1" @click.stop="toggleSel(r.f, { ctrlKey: true })">
                  <UiIcon v-if="r.selected" name="check" :size="11" />
                </button>
              </span>
              <span v-if="r.fav" class="gstar"><UiIcon name="star" :size="12" /></span>
              <div class="gridicon" :class="'ft-' + r.icon">
                <FileThumbnail v-if="!r.f.isDir && r.f.thumbnail" :source="r.f.thumbnail" :icon="r.icon" :size="32" :failures="thumbErrors" @failed="markThumbError" />
                <UiIcon v-else :name="r.icon" :size="32" />
              </div>
              <div class="gridname" :title="r.f.name">
                <template v-if="r.parts">
                  <template v-for="(p, i) in r.parts" :key="i"><mark v-if="p.hit" class="hl">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template>
                </template>
                <template v-else>{{ r.f.name }}</template>
              </div>
              <div class="gridinfo">{{ r.f.isDir ? '文件夹' : r.sizeText }}</div>
            </div>
            <div v-if="gridVirtualBottom > 0" aria-hidden="true" :style="{ gridColumn: '1 / -1', height: gridVirtualBottom + 'px' }"></div>
            <div v-if="!listShown.length" class="workspace-empty-state" style="grid-column:1/-1">
              <UiIcon :name="mode === 'trash' ? 'trash' : mode === 'search' ? 'search' : mode === 'favorite' ? 'star' : 'folder'" :size="36" />
              <span class="wes-title">{{ mode === 'trash' ? '回收站为空' : mode === 'search' ? '没有找到匹配文件' : mode === 'favorite' ? '暂无收藏' : '空目录' }}</span>
            </div>
          </div>
          </template>

          <!-- 底部状态栏 -->
          <footer v-if="!(mode === 'trash' && hasIntegratedTrash) && !error" class="pan-statusbar" aria-label="目录状态">
            <span>
              共 {{ statusSummary.total }} 项
              <template v-if="statusSummary.folders || statusSummary.fileCount">（<template v-if="statusSummary.folders">{{ statusSummary.folders }} 个文件夹</template><template v-if="statusSummary.folders && statusSummary.fileCount">，</template><template v-if="statusSummary.fileCount">{{ statusSummary.fileCount }} 个文件</template>）</template>
            </span>
            <span v-if="statusSummary.totalSizeText" class="ps-sep">·</span>
            <span v-if="statusSummary.totalSizeText">总计 {{ statusSummary.totalSizeText }}</span>
            <span v-if="statusSummary.selCount > 0" class="ps-selected">已选 {{ statusSummary.selCount }} 项<template v-if="statusSummary.selSizeText">（{{ statusSummary.selSizeText }}）</template></span>
          </footer>
        </DragDropZone>
      </div>
    </template>

    <!-- 右键菜单 -->
    <Modal v-if="modal === 'export'" title="导出文档" width="420px" @close="!modalBusy && (modal = null)">
      <div class="field">
        <label>{{ modalFile.name }}</label>
        <UiSelect v-model="exportFormat" :options="modalFile.export_formats.map(value => ({ value, label: value.toUpperCase() }))" :disabled="modalBusy" aria-label="导出格式" block />
        <p class="hint">导出至本地新文件。已有文件不会被覆盖。</p>
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button v-if="caps.webEdit" class="btn" :disabled="modalBusy" @click="openExportSource">网页打开</button>
        <button class="btn primary" :disabled="modalBusy" @click="exportDocument">{{ modalBusy ? '导出中…' : '另存为' }}</button>
      </template>
    </Modal>
    <ContextMenu v-if="menu" :x="menu.x" :y="menu.y" :items="menu.items" @close="menu = null" @select="onMenuSelect" />

    <!-- 文件夹悬停预览 -->
    <teleport to="body">
      <div
        v-if="hoverPreview"
        class="folder-preview"
        :style="{ left: hoverPreview.x + 'px', top: hoverPreview.y + 'px' }"
        @mouseenter="onPreviewEnter"
        @mouseleave="onPreviewLeave"
      >
        <div class="fp-head"><UiIcon name="folder" :size="13" /> {{ hoverPreview.name }}</div>
        <div v-if="hoverPreview.loading" class="fp-empty"><span class="spin"></span></div>
        <div v-else-if="hoverPreview.failed" class="fp-empty">暂时无法预览此文件夹</div>
        <div v-else-if="!hoverPreview.items.length" class="fp-empty">空文件夹</div>
        <div
          v-else
          v-for="f in hoverPreview.items"
          :key="f.file_id"
          class="fp-item"
          @click="openPreviewItem(f)"
        >
          <UiIcon :name="iconOf(f)" :size="13" :class="'ft-' + iconOf(f)" />
          <span class="fp-name">{{ f.name }}</span>
          <span class="fp-size">{{ f.isDir ? '' : formatBytes(f.size) }}</span>
        </div>
      </div>
    </teleport>



    <Modal v-if="modal === 'trash-choice' && trashChoice" title="选择回收站" width="460px" @close="modal = null">
      <p class="it-choice-label">将选中的 {{ trashChoice.ids.length }} 项移到哪里？</p>
      <button type="button" class="it-choice" @click="submitTrash(trashChoice, true)">
        <UiIcon name="restore" :size="18" />
        <span><strong>Mnemo 回收站</strong>可在本机原地还原。文件移到当前网盘根目录的专用文件夹，继续占用网盘空间，其他设备也能看到。原位置仅保存在本机。</span>
      </button>
      <button type="button" class="it-choice" @click="submitTrash(trashChoice, false)">
        <UiIcon name="trash" :size="18" />
        <span><strong>网盘原生回收站</strong>{{ caps.trashRestore ? '支持从本机记录还原。' : '需在网盘官网还原。' }}保留期限由网盘决定，到期可能自动清理。</span>
      </button>
      <template #actions><button type="button" class="btn" @click="modal = null">取消</button></template>
    </Modal>

    <!-- 新建文件夹 -->
    <Modal v-if="modal === 'mkdir'" title="新建文件夹" @close="modal = null">
      <div class="field">
        <label>文件夹名称</label>
        <input class="input" v-model="inputText" placeholder="输入文件夹名称" @keyup.enter="doMkdir" autofocus :disabled="modalBusy" />
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button class="btn primary" :disabled="!inputText.trim() || modalBusy" @click="doMkdir">
          <span v-if="modalBusy" class="spin spin-on-primary"></span>
          {{ modalBusy ? '创建中…' : '创建' }}
        </button>
      </template>
    </Modal>

    <!-- 重命名 -->
    <Modal v-if="modal === 'rename'" title="重命名" @close="modal = null">
      <div class="field">
        <label>新名称</label>
        <input class="input" v-model="inputText" placeholder="输入新名称" @keyup.enter="doRename" autofocus :disabled="modalBusy" />
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button class="btn primary" :disabled="!inputText.trim() || modalBusy" @click="doRename">
          <span v-if="modalBusy" class="spin spin-on-primary"></span>
          {{ modalBusy ? '保存中…' : '确定' }}
        </button>
      </template>
    </Modal>

    <!-- 创建分享 -->
    <Modal v-if="modal === 'share'" title="创建分享" @close="modal = null">
      <SharePrivacyNotice :caps="caps" />
      <div class="field">
        <label>分享名称</label>
        <input class="input" v-model="shareForm.name" :disabled="modalBusy" />
      </div>
      <div class="field" v-if="caps.shareExpiration">
        <label>有效期（可选）</label>
        <UiSelect
          v-model="shareForm.expiration"
          block
          :disabled="modalBusy"
          :options="shareExpirationOptions"
        />
      </div>
      <div class="field" v-if="caps.sharePassword">
        <label>提取码（可选）</label>
        <input class="input" v-model="shareForm.password" placeholder="留空自动生成或公开分享" :disabled="modalBusy" />
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button class="btn primary" :disabled="modalBusy" @click="doShare">
          <span v-if="modalBusy" class="spin spin-on-primary"></span>
          {{ modalBusy ? '创建中…' : '创建并复制链接' }}
        </button>
      </template>
    </Modal>

    <!-- 云离线下载 -->
    <Modal v-if="modal === 'offline'" title="云离线下载" @close="modal = null">
      <div class="field">
        <label>离线下载链接（支持磁力链接、HTTP、ed2k）</label>
        <textarea class="textarea" v-model="inputText" placeholder="magnet:?xt=urn:btih:…" rows="3" :disabled="modalBusy"></textarea>
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button class="btn primary" :disabled="!inputText.trim() || modalBusy" @click="doOffline">
          <span v-if="modalBusy" class="spin spin-on-primary"></span>
          {{ modalBusy ? '提交中…' : '提交' }}
        </button>
      </template>
    </Modal>

    <!-- 跨盘迁移 -->
    <Modal v-if="modal === 'migrate'" title="迁移到其他网盘" @close="modal = null">
      <p v-if="migrationPreview" class="hint">{{ migrationPreview.files }} 个文件 · {{ formatBytes(migrationPreview.bytes) }}<template v-if="migrationPreview.conflicts.length"> · {{ migrationPreview.conflicts.length }} 个同名项目（如 {{ migrationPreview.conflicts.slice(0,3).join('、') }} 等，同名将自动重命名）</template></p>
      <p v-if="migrationPreview?.transferMode === 'spool'" class="hint">经本机临时中转：最大文件 {{ formatBytes(migrationPreview.tempBytes) }}，临时磁盘剩余 {{ formatBytes(migrationPreview.tempAvailable) }}。</p>
      <p v-for="warning in migrationPreview?.warnings || []" :key="warning" role="alert">{{ warning }}</p>
      <div class="field">
        <label>来源账号</label>
        <div class="account-inline"><img :src="providerIconUrl(providerMetaOf(account, providers))" alt="" />{{ providerMetaOf(account, providers).label }} · {{ accountName(account) }}</div>
      </div>
      <div class="field">
        <label>目标账号</label>
        <UiSelect
          v-model="migrateTarget"
          block
          :disabled="modalBusy"
          placeholder="选择目标账号"
          :options="migrateAccounts.map((a) => ({ value: a.user_id, label: `${providerMetaOf(a, providers).label} · ${accountName(a)}`, img: providerIconUrl(providerMetaOf(a, providers)) }))"
        />
        <div class="hint" v-if="!migrateAccounts.length">暂无其他可用账号，请先添加目标网盘账号</div>
      </div>
      <div class="field" v-if="migrateTarget">
        <label>目标目录</label>
        <div class="panel-row" style="display:flex;gap:6px;align-items:center">
          <input class="input" style="flex:1" :value="migrateDirName" readonly placeholder="根目录" />
          <button class="btn sm" :disabled="modalBusy" @click="migrateDirPick = true">选择目录</button>
        </div>
      </div>
      <template #actions>
        <button class="btn" :disabled="modalBusy" @click="modal = null">取消</button>
        <button class="btn" :disabled="!migrateTargetAcc || modalBusy || migrationChecking" @click="checkMigration">{{ migrationChecking ? '检查中…' : '检查' }}</button>
        <button class="btn primary" :disabled="!migrateTargetAcc || modalBusy || migrationChecking" @click="doMigrate">
          <span v-if="modalBusy" class="spin spin-on-primary"></span>
          {{ modalBusy ? '创建任务中…' : '开始迁移' }}
        </button>
      </template>
    </Modal>

    <!-- 移动到 / 复制到 -->
    <SelectDirModal
      v-if="modal === 'movedir' || modal === 'copydir'"
      :title="modal === 'movedir' ? '移动到' : '复制到'"
      :account="account"
      :providers="providers"
      @close="modal = null"
      @select="onDirPicked"
      @toast="(m, t) => emit('toast', m, t)"
    />

    <!-- 迁移目标目录（浏览目标账号） -->
    <SelectDirModal
      v-if="migrateDirPick && migrateTargetAcc"
      title="选择目标目录"
      :account="migrateTargetAcc"
      :providers="providers"
      @close="migrateDirPick = false"
      @select="(d) => { migrateDir = d.id; migrateDirName = d.name; migrateDirPick = false }"
      @toast="(m, t) => emit('toast', m, t)"
    />

    <!-- 批量重命名 -->
    <RenameMultiModal
      v-if="modal === 'renamemulti'"
      :account="account"
      :files="modalFile"
      @close="modal = null"
      @done="refresh"
      @toast="(m, t) => emit('toast', m, t)"
    />

    <!-- 属性 -->
    <FileVersions v-if="modal === 'versions'" :user="uid" :drive="did" :file="modalFile" @close="modal = null" @toast="(message, type) => emit('toast', message, type)" />
    <Modal v-if="modal === 'detail'" title="属性" @close="modal = null">
      <div class="kv-row"><span class="kv-label">名称</span><span style="user-select:text">{{ modalFile.name }}</span></div>
      <div class="kv-row"><span class="kv-label">类型</span><span>{{ modalFile.isDir ? '文件夹' : (modalFile.category || extOf(modalFile.name) || '文件') }}</span></div>
      <div class="kv-row" v-if="!modalFile.isDir"><span class="kv-label">大小</span><span>{{ formatBytes(modalFile.size) }}</span></div>
      <div class="kv-row"><span class="kv-label">修改时间</span><span>{{ formatTime(modalFile.time) }}</span></div>
      <div class="kv-row"><span class="kv-label">文件 ID</span><span style="user-select:text;font-size: 12px">{{ modalFile.file_id }}</span></div>
      <template #actions>
        <button class="btn primary" @click="modal = null">关闭</button>
      </template>
    </Modal>
    <DeletionHistory v-if="showDeletionHistory && props.account" :key="uid + ':' + did" :account="props.account" @close="showDeletionHistory = false" @toast="(...args) => emit('toast', ...args)" />
    <ConfirmModal v-if="confirmDialog" :title="confirmDialog.title" :message="confirmDialog.message" :okText="confirmDialog.okText" :danger="confirmDialog.danger" @ok="handleConfirmOk" @cancel="closeConfirm" />

    <!-- 上传同名文件冲突选择 -->
    <Modal v-if="conflictModal" title="同名文件已存在" @close="conflictModal.onPolicy(null)">
      <div class="conflict-body">
        <p class="conflict-msg">目标目录已存在同名文件：</p>
        <div class="conflict-files">
          <span v-for="n in conflictModal.names.slice(0, 5)" :key="n" class="conflict-file">{{ n }}</span>
          <span v-if="conflictModal.names.length > 5" class="conflict-more">等 {{ conflictModal.names.length }} 个文件</span>
        </div>
        <p class="conflict-q">请选择处理方式：</p>
        <div class="conflict-actions">
          <button class="btn" @click="conflictModal.onPolicy(null)">取消上传</button>
          <button v-if="uploadConflictPolicies.includes('overwrite')" class="btn primary" @click="conflictModal.onPolicy('overwrite')">覆盖</button>
          <button v-if="uploadConflictPolicies.includes('rename')" class="btn" @click="conflictModal.onPolicy('rename')">自动重命名</button>
          <button v-if="uploadConflictPolicies.includes('skip')" class="btn ghost" @click="conflictModal.onPolicy('skip')">跳过</button>
        </div>
      </div>
    </Modal>
  </div>
</template>

<style scoped>
.tree-load-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 5px 8px 5px 28px;
  color: var(--color-error);
  font-size: 11px;
}
.tree-load-error button {
  padding: 1px 5px;
  border: 1px solid currentColor;
  border-radius: 4px;
  color: inherit;
  background: transparent;
  font: inherit;
  cursor: pointer;
}
mark.hl {
  background: color-mix(in srgb, var(--color-warning) 35%, transparent);
  color: inherit;
  border-radius: 2px;
  padding: 0 1px;
}
.conflict-body { padding: 8px 0; }
.conflict-msg { color: var(--text-secondary); margin-bottom: 8px; }
.conflict-files { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.conflict-file { background: var(--bg-subtle); padding: 2px 8px; border-radius: var(--radius-sm); font-size: 12px; color: var(--text-primary); }
.conflict-more { font-size: 12px; color: var(--text-tertiary); align-self: center; }
.conflict-q { color: var(--text-primary); margin-bottom: 12px; }
.conflict-actions { display: flex; gap: 8px; justify-content: flex-end; }
.fileitem.clipboard-cut, .griditem.clipboard-cut { opacity: .72; transition: opacity var(--motion-fast) var(--motion-ease); }
.tree-recent-item .tn-remove {
  margin-left: auto; width: 18px; height: 18px; border: 0; border-radius: 4px;
  display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0;
  background: transparent; color: var(--text-tertiary); cursor: pointer;
  opacity: 0; transition: opacity var(--motion-fast) var(--motion-ease), background-color var(--motion-fast) var(--motion-ease);
}
.tree-recent-item:hover .tn-remove, .tree-recent-item:focus-within .tn-remove { opacity: 1; }
.tree-recent-item .tn-remove:hover { background: var(--bg-active); color: var(--text-primary); }
</style>
