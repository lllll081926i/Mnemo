// 全局快捷键注册表。所有应用级快捷键在此声明一次：
// - onKey 处理函数通过 matchShortcut 查表执行，避免散落的 e.code 判断
// - 设置页「快捷键」面板直接读取同一份数据，文案与行为不会脱节
//
// keys 规范：修饰键使用 ctrl / shift / alt，主键使用 KeyboardEvent.code
// （如 KeyU、Digit1、Backslash、F5、Delete、Enter、Backspace）。
// ctrl 在 macOS 上自动匹配 metaKey。

export const shortcuts = [
  { id: 'switch:pan', scope: 'global', keys: { alt: true, code: 'Digit1' }, label: '切换到网盘' },
  { id: 'switch:transfer', scope: 'global', keys: { alt: true, code: 'Digit2' }, label: '切换到传输' },
  { id: 'switch:sync', scope: 'global', keys: { alt: true, code: 'Digit3' }, label: '切换到同步' },
  { id: 'switch:share', scope: 'global', keys: { alt: true, code: 'Digit4' }, label: '切换到分享' },
  { id: 'switch:settings', scope: 'global', keys: { alt: true, code: 'Digit5' }, label: '切换到设置' },
  { id: 'global:search', scope: 'global', keys: { ctrl: true, shift: true, code: 'KeyF' }, label: '跨盘搜索' },
  { id: 'global:quick-open', scope: 'global', keys: { ctrl: true, code: 'KeyP' }, label: '快捷命令面板', alias: ['KeyK'] },
  { id: 'global:dual-pane', scope: 'pan', keys: { ctrl: true, code: 'Backslash' }, label: '切换双栏' },

  { id: 'pan:select-all', scope: 'pan', keys: { ctrl: true, code: 'KeyA' }, label: '全选' },
  { id: 'pan:copy', scope: 'pan', keys: { ctrl: true, code: 'KeyC' }, label: '复制选中文件' },
  { id: 'pan:cut', scope: 'pan', keys: { ctrl: true, code: 'KeyX' }, label: '剪切选中文件' },
  { id: 'pan:paste', scope: 'pan', keys: { ctrl: true, code: 'KeyV' }, label: '粘贴到当前目录' },
  { id: 'pan:search', scope: 'pan', keys: { ctrl: true, code: 'KeyF' }, label: '搜索当前网盘' },
  { id: 'pan:new-folder', scope: 'pan', keys: { ctrl: true, shift: true, code: 'KeyN' }, label: '新建文件夹' },
  { id: 'pan:upload', scope: 'pan', keys: { ctrl: true, code: 'KeyU' }, label: '上传文件' },
  { id: 'pan:home', scope: 'pan', keys: { ctrl: true, code: 'KeyH' }, label: '回到根目录' },
  { id: 'pan:share', scope: 'pan', keys: { ctrl: true, shift: true, code: 'KeyS' }, label: '分享选中文件' },
  { id: 'pan:refresh', scope: 'pan', keys: { code: 'F5' }, label: '刷新目录' },
  { id: 'pan:rename', scope: 'pan', keys: { code: 'F2' }, label: '重命名' },
  { id: 'pan:delete', scope: 'pan', keys: { code: 'Delete' }, label: '移入回收站' },
  { id: 'pan:open', scope: 'pan', keys: { code: 'Enter' }, label: '打开文件' },
  { id: 'pan:up', scope: 'pan', keys: { code: 'Backspace' }, label: '返回上级目录' },
  { id: 'pan:clear-selection', scope: 'pan', keys: { code: 'Escape' }, label: '取消选择' },
]

const codeLabels = {
  Backslash: '\\', Backspace: 'Backspace', Delete: 'Delete', Enter: 'Enter', Escape: 'Esc',
  Space: 'Space', ArrowUp: '↑', ArrowDown: '↓', ArrowLeft: '←', ArrowRight: '→',
}

export function formatShortcut(keys) {
  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || '')
  const parts = []
  if (keys.ctrl) parts.push(isMac ? '⌘' : 'Ctrl')
  if (keys.shift) parts.push(isMac ? '⇧' : 'Shift')
  if (keys.alt) parts.push(isMac ? '⌥' : 'Alt')
  const code = keys.code || ''
  if (code) {
    if (code.startsWith('Key')) parts.push(code.slice(3))
    else if (code.startsWith('Digit')) parts.push(code.slice(5))
    else parts.push(codeLabels[code] || code)
  }
  return parts.join(isMac ? '' : '+')
}

function matches(event, keys) {
  const ctrl = keys.ctrl ? (event.ctrlKey || event.metaKey) : !(event.ctrlKey || event.metaKey)
  const shift = keys.shift ? event.shiftKey : !event.shiftKey
  const alt = keys.alt ? event.altKey : !event.altKey
  return ctrl && shift && alt && event.code === keys.code
}

// matchShortcut 返回第一个匹配的快捷键定义；没有匹配时返回 null。
// alias 中任一 code 命中也算匹配（如 Ctrl+P / Ctrl+K）。
export function matchShortcut(event, scope) {
  if (!event || event.isComposing || event.keyCode === 229) return null
  for (const shortcut of shortcuts) {
    if (scope && shortcut.scope !== 'global' && shortcut.scope !== scope) continue
    if (matches(event, shortcut.keys)) return shortcut
    if (shortcut.alias?.some((code) => matches(event, { ...shortcut.keys, code }))) return shortcut
  }
  return null
}

export function shortcutsForDisplay(scope) {
  return shortcuts.filter((shortcut) => !scope || shortcut.scope === scope)
}
