import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  refreshAccountSilently: vi.fn(),
  refreshAccountNow: vi.fn(),
  accountName: vi.fn(account => account?.user_id || ''),
  providerIconUrl: vi.fn(() => ''),
  providerMetaOf: vi.fn(() => ({ label: '网盘' })),
  formatBytes: vi.fn(value => `${value} B`),
}))
const health = vi.hoisted(() => ({ recordAccountHealth: vi.fn() }))

vi.mock('../api', () => api)
vi.mock('../workspace', () => health)

import AccountAvatar from './AccountAvatar.vue'

let wrapper
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  document.body.replaceChildren()
  vi.clearAllMocks()
})

describe('账号容量刷新', () => {
  it('手动刷新等待静默请求后再强制请求，显示最新容量', async () => {
    let finishSilent
    const account = { user_id: 'quota:manual', token: {}, usage: null }
    api.refreshAccountSilently.mockImplementation(() => new Promise(resolve => { finishSilent = resolve }))
    api.refreshAccountNow.mockResolvedValue({ ...account, usage: { size: 100, used: 40 } })
    wrapper = mount(AccountAvatar, { props: { account }, global: { stubs: { UiIcon: true } } })
    const manual = wrapper.vm.manualRefresh()
    expect(api.refreshAccountNow).not.toHaveBeenCalled()

    finishSilent({ ...account, usage: { size: 100, used: 20 } })
    await manual
    expect(api.refreshAccountNow).toHaveBeenCalledOnce()
    expect(wrapper.vm.used).toBe(40)
    expect(health.recordAccountHealth).toHaveBeenCalledWith(account.user_id)
  })

  it('强制刷新失败时在容量弹窗显示提示', async () => {
    const account = { user_id: 'quota:failure', token: {}, usage: null }
    api.refreshAccountSilently.mockResolvedValue(account)
    api.refreshAccountNow.mockRejectedValue(new Error('网络失败'))
    wrapper = mount(AccountAvatar, { props: { account }, global: { stubs: { UiIcon: true } } })
    await flushPromises()
    wrapper.vm.show = true
    await wrapper.vm.manualRefresh()
    await flushPromises()
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('刷新失败')
  })

  it('同时展示每日下载限额与每月总下载限额及剩余量', async () => {
    const account = {
      user_id: 'pikpak_free',
      token: {},
      usage: { size: 600, used: 100 },
      download_quota: { size: 200, used: 50, description: '免费账号每日下载限额（00:00 重置）' },
      monthly_download_quota: { size: 4000, used: 500, description: '自然月下行下载限额（每月 1 日重置）' },
    }
    api.refreshAccountSilently.mockResolvedValue(account)
    wrapper = mount(AccountAvatar, { props: { account }, global: { stubs: { UiIcon: true } } })
    await flushPromises()
    wrapper.vm.show = true
    await nextTick()
    const text = document.body.querySelector('.acc-pop')?.textContent || ''
    expect(text).toContain('每日下载限额')
    expect(text).toContain('剩余 150 B')
    expect(text).toContain('本月下载限额')
    expect(text).toContain('剩余 3500 B')
  })
})

describe('容量弹窗键盘访问', () => {
  it('焦点进入头像可打开弹窗，Escape 关闭并收回焦点', async () => {
    vi.useFakeTimers()
    try {
      const account = { user_id: 'quota:keyboard', token: {}, usage: null }
      api.refreshAccountSilently.mockResolvedValue(account)
      wrapper = mount(AccountAvatar, { attachTo: document.body, props: { account }, global: { stubs: { UiIcon: true } } })
      const root = wrapper.get('.acc-ava')
      expect(root.attributes('tabindex')).toBe('0')
      root.element.focus()
      await vi.advanceTimersByTimeAsync(200)
      expect(wrapper.vm.show).toBe(true)
      expect(document.body.querySelector('.acc-pop')).toBeTruthy()

      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
      await nextTick()
      expect(wrapper.vm.show).toBe(false)
      expect(document.activeElement).toBe(root.element)
    } finally {
      vi.useRealTimers()
    }
  })
})
