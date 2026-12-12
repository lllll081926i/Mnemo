import { createApp } from 'vue'
import { Environment } from '../wailsjs/runtime/runtime'
import './styles/design-tokens.css'
import './styles/main.css'
import { applyThemeStyle, isDarkMode } from './appearance'

async function start() {
  try {
    const { platform } = await Environment()
    document.documentElement.dataset.platform = platform
  } catch { /* 浏览器预览默认保留自绘窗口按钮。 */ }
  const host = window.go?.app?.PreviewHost
  if (host) {
    const seed = await host.Config()
    const pendingSaves = new Set()
    window.go.app.App = new Proxy({}, { get: (_, method) => (...args) => {
      const request = host.Invoke(method, args)
      if (method === 'SaveCloudTextFile' || method === 'SaveCloudTextFileWithEncoding') {
        pendingSaves.add(request)
        request.then(() => pendingSaves.delete(request), () => pendingSaves.delete(request))
      }
      return request
    } })
    window.__mnemoPreviewDrain = () => Promise.allSettled([...pendingSaves])
    window.__mnemoPreviewHasPendingSave = () => pendingSaves.size > 0
    window.__mnemoPreviewPrefs = seed.preferences || {}
    const media = ['image', 'audio', 'video'].includes(seed.kind)
    document.documentElement.classList.add('preview-window')
    document.documentElement.classList.toggle('media-preview', media)
    document.documentElement.classList.toggle('dark', media || isDarkMode(seed.preferences?.theme || 'system'))
    applyThemeStyle()
    document.documentElement.classList.toggle('oled', seed.preferences?.oledBackground === true)
    const { default: PreviewWindow } = await import('./PreviewWindow.vue')
    createApp(PreviewWindow, { seed }).mount('#app')
  } else {
    const { default: App } = await import('./App.vue')
    createApp(App).mount('#app')
  }
}
start().catch(() => { document.getElementById('app').textContent = '预览窗口启动失败，请关闭后重新打开。' })
