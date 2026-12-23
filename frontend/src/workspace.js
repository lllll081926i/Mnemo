import { reactive } from 'vue'
import { DOWNLOAD_SOUNDS } from './download-sounds'

function providerFromUserId(userId) {
  const value = String(userId || '')
  const colon = value.indexOf(':')
  if (colon > 0 && (value.startsWith('webdav:') || value.startsWith('s3:'))) return value.slice(0, colon)
  const underscore = value.indexOf('_')
  return underscore > 0 ? value.slice(0, underscore) : ''
}

// Keep the persistent cache identity in one place so normal directory loads
// and startup root prewarming always address the same on-disk snapshot.
export function directoryCacheKey(userId, driveId, mode = 'list', dirId = '', keyword = '') {
  return [providerFromUserId(userId), userId, driveId, mode, dirId || '', keyword || '']
    .map(value => encodeURIComponent(String(value ?? '')))
    .join('|')
}

export function parseShareText(text) {
  const raw = String(text || '')
  const domains = {
    pikpak: ['mypikpak.com', 'mypikpak.net', 'pikpak.me'],
    guangya: ['guangyapan.com'],
    pan189: ['cloud.189.cn'],
    thunder: ['pan.xunlei.com'],
    aliopen: ['alipan.com', 'aliyundrive.com'],
    pan123: ['123pan.com', '123pan.cn', '123684.com', '123865.com', '123912.com'],
  }
  const allDomains = Object.values(domains).flat().map(d => d.replace(/\./g, '\\.')).join('|')
  const match = raw.match(/https?:\/\/[^\s<>"'，。；）)]+/i)
    || raw.match(new RegExp(`(?:www\\.)?(?:${allDomains})\\/[^\\s<>"'，。；）)]+`, 'i'))
  if (!match) return { url: '', password: '', provider: '' }
  const normalizedUrl = /^https?:\/\//i.test(match[0]) ? match[0] : `https://${match[0]}`
  try {
    const url = new URL(normalizedUrl)
    const host = url.hostname.toLowerCase()
    const provider = Object.keys(domains).find(key => domains[key].some(domain => host === domain || host.endsWith('.' + domain))) || ''
    // 先将 URL 本身从文本中移除，避免把链接路径中包含的 code 片段误判为提取码
    const restText = raw.replace(match[0], ' ')
    const code = restText.match(/(?:提取码|访问码|密码|code)\s*[:：=]?\s*([a-z0-9]{4,8})/i)
    const queryPwd = url.searchParams.get('pwd')
      || url.searchParams.get('code')
      || url.searchParams.get('password')
      || url.searchParams.get('p')
      || url.searchParams.get('SharePwd')
      || url.searchParams.get('sharePwd')
      || url.searchParams.get('pass_code')
      || url.searchParams.get('passcode')
      || ''
    return { url: url.href, password: code?.[1] || queryPwd, provider }
  } catch { return { url: '', password: '', provider: '' } }
}

export const accountHealth = reactive({})

export function syncAccountAuthState(accounts) {
  for (const account of accounts) {
    const userId = account.user_id
    if (!userId) continue
    if (account.auth_state === 'reauth_required') {
      accountHealth[userId] = { status: 'auth', message: '登录凭据已过期，请重新授权', checkedAt: Date.now() }
    } else if (accountHealth[userId]?.status === 'auth') {
      delete accountHealth[userId]
    } else if (account.usage?.status === 'available' && accountHealth[userId] && accountHealth[userId].status !== 'ok') {
      accountHealth[userId] = { status: 'ok', message: '', checkedAt: Date.now() }
    }
  }
}

function rawErrorText(error) {
  const main = String(error?.message || error || '').replace(/^Error:\s*/i, '').trim()
  const cause = error?.cause ? String(error.cause?.message || error.cause || '').replace(/^Error:\s*/i, '').trim() : ''
  return cause && !main.includes(cause) ? `${main} ${cause}` : main
}

// Convert provider/HTTP implementation details into short, actionable copy.
// The raw error remains available to the logger, but never reaches the UI.
export function driveErrorNotice(error, action = '网盘操作') {
  const text = rawErrorText(error)
  const normalized = text.toLowerCase()
  if (/保存账号后核对失败/.test(text)) return { category: 'storage', type: 'error', message: '无法确认登录信息已保存，请检查账号目录后重新登录。' }
  if (/系统密钥库不可用|保存密码后核对失败/.test(text)) return { category: 'storage', type: 'error', message: '本机密码未能安全保存。请解锁系统密钥库，或取消勾选后再登录。' }
  if (/无法读取已保存的密码|没有可用的已保存密码/.test(text)) return { category: 'storage', type: 'error', message: '无法读取本机密码，请切换为手动输入。' }
  if (/webdav: DELETE/i.test(text)) {
    if (text.includes('坚果云拒绝删除顶层同步文件夹')) return { category: 'permission', type: 'warn', message: '坚果云拒绝删除顶层同步文件夹，请在坚果云网页端管理。未逐项删除文件。' }
    if (/DELETE 207/i.test(text)) return { category: 'response', type: 'warn', message: '文件夹可能只删除了部分内容，请刷新核对，并检查子项权限和文件锁。' }
    if (/DELETE 423/i.test(text)) return { category: 'permission', type: 'warn', message: '文件夹或子项被锁定，请关闭占用文件的程序后再试。' }
    if (text.includes('服务器拒绝删除整个文件夹')) return { category: 'permission', type: 'warn', message: '服务器拒绝删除整个文件夹，请检查目录权限或到网盘官网管理。未逐项删除文件。' }
    if (/未确认|未删除|拒绝删除挂载|重定向目标|无法安全确认/.test(text)) return { category: 'response', type: 'warn', message: '无法确认删除结果或目标路径，请刷新核对。' }
  }
  const retry = text.match(/(?:上次检查受到限流|上次检查失败)，当前处于请求冷却期，请在 [\d: -]+ 后重试|最近一次检查已完成，请在 [\d:]+ 后重试/)
  if (retry) return { category: 'cooldown', type: 'info', message: retry[0] }
  if (/授权服务.*不可用|deleted_client|invalid_client/.test(normalized)) {
    return { category: 'service', type: 'error', message: '授权服务暂不可用，请等待恢复或配置可信的自建授权服务' }
  }
  if (/401|unauthorized|invalid_grant|invalid[_ -]?token|token.*expir|登录.*失效|凭据.*失效|重新登录/.test(normalized)) {
    const message = /登录|连接|验证/.test(action)
      ? '登录信息无效，请检查账号、密码或授权信息'
      : '网盘登录已失效，请重新登录'
    return { category: 'auth', type: 'warn', message }
  }
  if (/cancelled|canceled|context canceled|操作已取消|用户取消/.test(normalized)) {
    return { category: 'canceled', type: 'info', message: '操作已取消', silent: true }
  }
  if (/captcha_(?:retry|expired)|sms.?code|verify.?code|验证码.*(?:错|失效|过期)/.test(normalized)) {
    return { category: 'verification', type: 'warn', message: '验证码不正确或已过期，请重新获取后再试' }
  }
  if (/429|too many|rate.?limit|retry.?after|risk|风控|频繁|限流/.test(normalized)) {
    return { category: 'limited', type: 'warn', message: '请求过于频繁，请稍后再试' }
  }
  if (/quota|insufficient.?storage|no space|空间不足|容量不足|存储空间/.test(normalized)) {
    return { category: 'quota', type: 'warn', message: '网盘空间不足，请清理空间后重试' }
  }
  if (/403|forbidden|access.?denied|permission|权限不足|无权限|拒绝访问/.test(normalized)) {
    return { category: 'permission', type: 'warn', message: '没有权限完成此操作，请检查账号或文件权限' }
  }
  if (/404|not found|不存在|未找到/.test(normalized)) {
    return { category: 'notFound', type: 'warn', message: '目标文件或目录已不存在，请刷新后重试' }
  }
  if (/409|conflict|already exists|已存在|名称冲突/.test(normalized)) {
    return { category: 'conflict', type: 'warn', message: '目标位置存在同名项目，请更换名称或冲突处理方式' }
  }
  if (/not supported|unsupported|不支持|未实现/.test(normalized)) {
    return { category: 'unsupported', type: 'warn', message: action === '加载回收站' ? '当前授权不支持读取回收站，请通过官网管理' : '当前网盘不支持此操作' }
  }
  if (/timeout|timed out|network|fetch|dial tcp|connection|connect|eof|网络|超时|连接失败|无法连接/.test(normalized)) {
    return { category: 'network', type: 'error', message: `${action}失败，请检查网络或代理设置后重试` }
  }
  if (/http 5\d\d|status 5\d\d|bad gateway|service unavailable|gateway timeout|服务.*异常/.test(normalized)) {
    return { category: 'service', type: 'error', message: '网盘服务暂时不可用，请稍后重试' }
  }
  if (/incorrect|invalid.?password|bad.?credentials|login.?fail|密码.*错|账号.*错|授权信息.*错/.test(normalized)) {
    return { category: 'credentials', type: 'warn', message: '账号、密码或授权信息不正确，请检查后重试' }
  }
  if (action === '加载回收站') {
    return { category: 'response', type: 'error', message: '回收站暂时无法读取，请刷新重试；持续失败时请到官网检查' }
  }
  return { category: 'unknown', type: 'error', message: `${action}失败，请稍后重试` }
}

export function dispatchDriveNotice(notice) {
  if (!notice || notice.silent || typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent('mnemo:drive-notice', { detail: notice }))
}

export function recordAccountHealth(userId, error = null) {
  if (!userId) return
  const notice = error ? driveErrorNotice(error, '检查账号') : null
  if (notice?.category === 'cooldown') {
    const previous = accountHealth[userId]
    const status = notice.message.includes('限流') ? 'limited' : notice.message.includes('失败') ? 'error' : previous?.status || 'ok'
    accountHealth[userId] = { status, message: notice.message, checkedAt: previous?.checkedAt }
    return
  }
  const confirmedExpiry = error && /账号已从本机移除|账号和任务已保留|需要重新授权/.test(rawErrorText(error))
  const ambiguousAuth = notice?.category === 'auth' && !confirmedExpiry
  const message = ambiguousAuth ? '账号检查暂时失败，请稍后重试' : notice?.message || ''
  const status = !error ? 'ok'
    : ambiguousAuth ? 'error'
    : notice.category === 'auth' ? 'auth'
    : notice.category === 'quota' ? 'quota'
    : notice.category === 'limited' ? 'limited'
    : notice.category === 'network' ? 'network' : 'error'
  accountHealth[userId] = { status, message, checkedAt: Date.now() }
}
export const healthLabels = { ok: '正常', auth: '登录失效', quota: '空间不足', limited: '服务受限', network: '连接失败', error: '检查失败' }

export function cleanBackupPrefs(prefs) {
  const clean = {}
  for (const key of ['oledBackground', 'hoverPreview', 'downloadSound', 'autoCloseOnEnd', 'autoLoadSubtitles', 'defaultSortAsc']) if (typeof prefs?.[key] === 'boolean') clean[key] = prefs[key]
  for (const [key, [min, max]] of Object.entries({ defaultVolume: [0, 200], defaultSpeed: [0.25, 4], seekStep: [1, 300], sideWidth: [160, 500] })) if (Number.isFinite(prefs?.[key])) clean[key] = Math.max(min, Math.min(max, prefs[key]))
  if (['list', 'grid', 'columns'].includes(prefs?.viewMode)) clean.viewMode = prefs.viewMode
  if (['paper', 'mono'].includes(prefs?.themeStyle)) clean.themeStyle = prefs.themeStyle
  if (DOWNLOAD_SOUNDS.some(sound => sound.value === prefs?.downloadSoundType)) clean.downloadSoundType = prefs.downloadSoundType
  if (['name', 'time', 'size'].includes(prefs?.defaultSortKey)) clean.defaultSortKey = prefs.defaultSortKey
  if (Array.isArray(prefs?.accountOrder)) clean.accountOrder = [...new Set(prefs.accountOrder.filter(id => typeof id === 'string' && id.length < 512))]
  for (const key of ['accountAliases', 'accountIcons']) {
    clean[key] = Object.create(null)
    for (const [id, value] of Object.entries(prefs?.[key] || {})) {
      if (['__proto__', 'constructor', 'prototype'].includes(id) || typeof value !== 'string') continue
      if (key === 'accountAliases') clean[key][id] = value.slice(0, 40)
      else if (value.length <= 2_000_000 && (/^[\w.-]+\.svg$/.test(value) || /^data:image\/(png|jpeg|webp|svg\+xml);base64,/.test(value))) clean[key][id] = value
    }
  }
  return clean
}
