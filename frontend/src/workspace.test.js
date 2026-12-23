import { describe, it, expect } from 'vitest'
import { parseShareText, cleanBackupPrefs, recordAccountHealth, accountHealth, directoryCacheKey, driveErrorNotice, syncAccountAuthState } from './workspace'

describe('工作区辅助逻辑', () => {
  it('WebDAV 删除失败区分顶层、锁定和部分删除，不回显服务端正文', () => {
    expect(driveErrorNotice('webdav: DELETE 403 坚果云拒绝删除顶层同步文件夹').message).toContain('网页端')
    expect(driveErrorNotice('webdav: DELETE 423').message).toContain('锁定')
    expect(driveErrorNotice('webdav: DELETE 207 private').message).toContain('部分')
    expect(driveErrorNotice('webdav: DELETE 207 private').message).not.toContain('private')
  })
  it('主题和分栏偏好可以备份，无效风格不进入备份', () => {
    expect(cleanBackupPrefs({ themeStyle: 'mono', viewMode: 'columns' })).toMatchObject({ themeStyle: 'mono', viewMode: 'columns' })
    expect(cleanBackupPrefs({ themeStyle: 'external', viewMode: 'invalid' })).not.toHaveProperty('themeStyle')
    expect(cleanBackupPrefs({ themeStyle: 'external', viewMode: 'invalid' })).not.toHaveProperty('viewMode')
  })
  it('回收站失败提供恢复动作，隐藏原始协议错误', () => {
    expect(driveErrorNotice('响应缺少 list request_id=private', '加载回收站')).toMatchObject({ category: 'response', message: expect.stringContaining('官网检查') })
    expect(driveErrorNotice('Open 授权不支持读取回收站', '加载回收站')).toMatchObject({ category: 'unsupported', message: expect.stringContaining('官网管理') })
  })
  it('账号刷新只同步认证状态，不覆盖网络和容量诊断', () => {
    accountHealth.networkAccount = { status: 'network' }
    accountHealth.quotaAccount = { status: 'quota' }
    accountHealth.authorizedAccount = { status: 'auth' }
    syncAccountAuthState(['networkAccount', 'quotaAccount', 'authorizedAccount'].map(user_id => ({ user_id })))
    expect(accountHealth.networkAccount.status).toBe('network')
    expect(accountHealth.quotaAccount.status).toBe('quota')
    expect(accountHealth.authorizedAccount).toBeUndefined()
    delete accountHealth.networkAccount
    delete accountHealth.quotaAccount
  })
  it('目录缓存键统一编码账号、存储和根目录标识', () => {
    expect(directoryCacheKey('webdav:home', 'webdav:home', 'list', '/', '')).toBe('webdav|webdav%3Ahome|webdav%3Ahome|list|%2F|')
    expect(directoryCacheKey('pikpak_user', 'drive', 'list', 'pikpak_root', '')).toBe('pikpak|pikpak_user|drive|list|pikpak_root|')
  })
  it('从分享文案提取链接、提取码和提供商，不接受仿冒域名', () => {
    expect(parseShareText('资料 https://www.alipan.com/s/abc 提取码：A1b2')).toEqual({url:'https://www.alipan.com/s/abc',password:'A1b2',provider:'aliopen'})
    expect(parseShareText('https://123pan.com/s/abc?pwd=1234').provider).toBe('pan123')
    expect(parseShareText('https://alipan.com.evil.test/s/a').provider).toBe('')
    expect(parseShareText('不是链接').url).toBe('')
  })
  it('备份白名单排除凭据并约束数据类型和数值范围', () => {
    const source = JSON.parse('{"token":"secret","proxy":"credential","defaultVolume":999,"downloadSound":"true","accountAliases":{"__proto__":"bad","one":"资料"},"accountOrder":["two","one","two"],"accountIcons":{"one":"https://example.test/image","two":"webdav.svg"}}')
    const clean = cleanBackupPrefs(source)
    expect(clean.token).toBeUndefined(); expect(clean.proxy).toBeUndefined()
    expect(clean.downloadSound).toBeUndefined(); expect(clean.defaultVolume).toBe(200)
    expect(clean.accountOrder).toEqual(['two','one'])
    expect(Object.hasOwn(clean.accountAliases,'__proto__')).toBe(false)
    expect(clean.accountIcons).toEqual({two:'webdav.svg'})
  })
  it('区分认证、网络、配额和风控错误，成功后清除错误状态', () => {
    for (const [message,status] of [['401 unauthorized','error'],['网盘登录已失效，账号已从本机移除: invalid_grant','auth'],['network timeout','network'],['空间不足','quota'],['429 风控','limited']]) {
      recordAccountHealth('one',message); expect(accountHealth.one.status).toBe(status)
    }
    recordAccountHealth('one', new Error('PikPak http 401 invalid_grant'))
    expect(accountHealth.one).toMatchObject({ status: 'error', message: '账号检查暂时失败，请稍后重试' })
    recordAccountHealth('one'); expect(accountHealth.one.status).toBe('ok'); expect(accountHealth.one.message).toBe('')
  })
  it('偏好备份保留两段下载音效选择，拒绝外部音频或无效值', () => {
    for (const downloadSoundType of ['sound-1', 'sound-2']) {
      expect(cleanBackupPrefs({ downloadSoundType }).downloadSoundType).toBe(downloadSoundType)
    }
    for (const downloadSoundType of ['sound-3', 'https://example.test/audio.mp3', '../audio.mp3']) {
      expect(cleanBackupPrefs({ downloadSoundType }).downloadSoundType).toBeUndefined()
    }
  })
  it('把网盘原始错误转换为可操作的统一提示，不暴露服务端详情', () => {
    for (const message of ['OpenList 的 Google 授权服务当前不可用，请等待服务恢复', 'deleted_client', 'invalid_client']) {
      expect(driveErrorNotice(message, '登录网盘')).toMatchObject({ category: 'service', message: '授权服务暂不可用，请等待恢复或配置可信的自建授权服务' })
    }
    expect(driveErrorNotice(new Error('http 401: invalid_grant secret-token'), '刷新账号')).toMatchObject({ category: 'auth', message: '网盘登录已失效，请重新登录' })
    expect(driveErrorNotice(new Error('dial tcp: i/o timeout'), '加载目录')).toMatchObject({ category: 'network', message: '加载目录失败，请检查网络或代理设置后重试' })
    expect(driveErrorNotice(new Error('HTTP 429 request_id=private'), '上传文件')).toMatchObject({ category: 'limited', message: '请求过于频繁，请稍后再试' })
    expect(driveErrorNotice(new Error('captcha_expired_189'), '登录网盘')).toMatchObject({ category: 'verification', message: '验证码不正确或已过期，请重新获取后再试' })
    expect(driveErrorNotice(new Error('HTTP 403 AccessDenied: internal-policy'), '打开文件')).toMatchObject({ category: 'permission', message: '没有权限完成此操作，请检查账号或文件权限' })
    expect(driveErrorNotice(new Error('upstream exploded: stack detail'), '创建文件夹').message).toBe('创建文件夹失败，请稍后重试')
  })
})
