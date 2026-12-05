import { describe, expect, it } from 'vitest'
import { matchShortcut, formatShortcut, shortcuts } from './shortcuts'

const event = (init) => ({ code: '', ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, isComposing: false, keyCode: 0, ...init })

describe('快捷键注册表', () => {
  it('每个快捷键 id 唯一且包含必需字段', () => {
    const ids = shortcuts.map((shortcut) => shortcut.id)
    expect(new Set(ids).size).toBe(ids.length)
    for (const shortcut of shortcuts) {
      expect(shortcut.keys.code).toBeTruthy()
      expect(shortcut.label).toBeTruthy()
      expect(['global', 'pan']).toContain(shortcut.scope)
    }
  })

  it('按修饰键精确匹配，多余或缺失的修饰键都不命中', () => {
    expect(matchShortcut(event({ code: 'KeyU', ctrlKey: true }), 'pan')?.id).toBe('pan:upload')
    expect(matchShortcut(event({ code: 'KeyU', ctrlKey: true, shiftKey: true }), 'pan')).toBeNull()
    expect(matchShortcut(event({ code: 'KeyU' }), 'pan')).toBeNull()
    expect(matchShortcut(event({ code: 'Delete' }), 'pan')?.id).toBe('pan:delete')
    expect(matchShortcut(event({ code: 'Delete', ctrlKey: true }), 'pan')).toBeNull()
  })

  it('macOS 上 ctrl 修饰符接受 metaKey', () => {
    expect(matchShortcut(event({ code: 'KeyP', metaKey: true }), 'global')?.id).toBe('global:quick-open')
    expect(matchShortcut(event({ code: 'KeyP', ctrlKey: true }), 'global')?.id).toBe('global:quick-open')
  })

  it('别名与作用域过滤', () => {
    expect(matchShortcut(event({ code: 'KeyK', ctrlKey: true }), 'global')?.id).toBe('global:quick-open')
    expect(matchShortcut(event({ code: 'KeyA', ctrlKey: true }), 'global')).toBeNull()
    expect(matchShortcut(event({ code: 'Digit2', altKey: true }), 'pan')?.id).toBe('switch:transfer')
    expect(matchShortcut(event({ code: 'KeyP', ctrlKey: true, isComposing: true }), 'global')).toBeNull()
  })

  it('格式化为可读的组合键', () => {
    expect(formatShortcut({ ctrl: true, shift: true, code: 'KeyN' })).toBe('Ctrl+Shift+N')
    expect(formatShortcut({ alt: true, code: 'Digit1' })).toBe('Alt+1')
    expect(formatShortcut({ code: 'Backslash' })).toBe('\\')
    expect(formatShortcut({ code: 'F5' })).toBe('F5')
  })
})
