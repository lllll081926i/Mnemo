// 阅读器沉浸式 Chrome 控制器：
// - 默认隐藏顶部状态栏与工具条，释放 100% 阅读画布
// - 单击正文非交互区域（排除文本拖选、按钮/链接/表单控件）平滑切换显隐
import { inject } from 'vue'

export const READER_CHROME_KEY = Symbol('mnemo.readerChrome')

export function useReaderChrome() {
  return inject(READER_CHROME_KEY, null)
}

export function shouldToggleReaderChrome(event) {
  if (!event || event.button !== 0 || event.defaultPrevented) return false
  if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return false
  const target = event.target
  if (target?.closest?.('a, button, input, textarea, select, label, [role="button"], [role="combobox"], [role="listbox"], .document-toolbar, .pptx-toolbar, .spreadsheet-toolbar, .pv-toolbar, .pv-search-bar, .pv-statusbar, .pv-ctl, .pv-edge, .pv-filmstrip, .pv-topbar, .md-code-copy')) {
    return false
  }
  const selection = typeof window !== 'undefined' ? window.getSelection?.() : null
  if (selection && !selection.isCollapsed && String(selection).trim().length > 0) return false
  return true
}
