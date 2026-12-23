# 已知问题与排查指南 (Known Issues)

本文档持续记录在真实网络、第三方服务端风控或特定环境下的已知限制、错误日志特征与应对解决方案。

---

## 一、Dropbox 授权后 Token 握手超时 (Network / Proxy)

### 1.1 现象描述
在系统浏览器中完成 Dropbox OAuth 授权后，页面成功重定向回本机监听的随机端口（`127.0.0.1:0`），但客户端界面提示登录失败，并在应用日志中输出如下错误：

```text
[WARN] HTTP request failed | time=... method=POST target=api.dropboxapi.com/oauth2/token error="Post \"https://api.dropboxapi.com/oauth2/token\": dial tcp 65.49.26.99:443: connectex: A connection attempt failed ..." duration=1m19.159s
[WARN] provider login failed | time=... provider=dropbox error="Post \"https://api.dropboxapi.com/oauth2/token\": ..." duration=1m19.159s
```

### 1.2 根本原因
- Dropbox 官方 API 域名（`api.dropboxapi.com` / `65.49.26.99`）在大陆网络环境下无法直连访问。
- 本地浏览器端因具备系统/浏览器层面的代理扩展可正常完成第一阶段网页授权，但在回调本机后，应用后台向 Dropbox 服务器换取 Access Token 时走的是原生 TCP 连接，直连握手被墙超时。

### 1.3 规避与解决方案
1. 打开应用「设置」页 ->「网络设置」-> 填写「网络代理」地址（如 `http://127.0.0.1:7890` 或 SOCKS5 代理）；
2. 保持代理客户端处于开启状态后重新发起 Dropbox 登录；
3. 或开启系统全局 TUN/TAP 模式代理。

---

## 二、PikPak 验证码通过后提示服务端风控 (Provider Risk Control)

### 2.1 现象描述
在登录 PikPak 账号时，应用已成功弹出并由用户完成了官方腾讯滑块人机验证（`txCaptcha.html`），但在提交登录请求时依然提示登录失败，日志输出：

```text
[WARN] PikPak sign-in request failed | time=... source=internal/drive/providers/pikpak/auth.go:575 error="PikPak access was prohibited by provider risk control; retry after 3600 seconds"
[WARN] provider login failed | time=... provider=pikpak error="PikPak access was prohibited by provider risk control; retry after 3600 seconds" duration=1.595s
```

### 2.2 根本原因
- PikPak 官方服务端针对频繁尝试登录、数据中心代理节点 IP（机房 IP）、或者异常设备指纹启用了高敏感度的服务端风控（Risk Control）；
- 当 IP/设备命中黑名单或风控阈值时，即使在前端成功通过了人机滑块，后端的 `sign-in` 请求依然会被服务端拒绝并返回风控错误。

### 2.3 规避与解决方案
1. **停止短时间高频重试**：触发风控后，服务端通常会有数分钟至数小时的 IP 惩罚期，切勿连续点击登录；
2. **更换干净的网络出口**：切换至家庭宽带原生 IP、手机热点，或使用纯净的住宅代理节点重试；
3. **网页端先行验证**：先在浏览器端登录 PikPak 官网，确认账号本身未被官方封禁。

---

## 三、WebDAV 各服务商预设图标与识别状态

| 服务商预设 | 图标资源 | 识别特征 | 状态 |
| :--- | :--- | :--- | :---: |
| 坚果云 (Jianguoyun) | `drive-icons/jianguoyun.svg` | `jianguoyun.com` / 名称含「坚果云」 | ✅ 正常识别 |
| InfiniCLOUD | `drive-icons/infinitycloud.svg` | `teracloud.jp` / `infini-cloud.net` / 名称含「InfiniCLOUD」「TeraCLOUD」 | ✅ 正常识别 |
| Nextcloud | `drive-icons/nextcloud.svg` | `nextcloud` / `remote.php/dav` | ✅ 正常识别 |
| ownCloud | `drive-icons/owncloud.svg` | `owncloud` | ✅ 正常识别 |
| Seafile | `drive-icons/seafile.svg` | `seafile` / `seafdav` | ✅ 正常识别 |
| OpenList / AList | `drive-icons/openlist.svg` | `openlist` / `alist` | ✅ 正常识别 |
| 群晖 Synology | `drive-icons/synology.svg` | `:5006` / 名称含「群晖」「Synology」 | ✅ 正常识别 |
| Koofr | `drive-icons/koofr.svg` | `koofr.net` / 名称含「Koofr」 | ✅ 正常识别 |
| Yandex Disk | `drive-icons/yandex.svg` | `yandex.com` / `yandex.ru` | ✅ 正常识别 |
| pCloud (EU/US) | `drive-icons/pcloud-eu.svg` / `drive-icons/pcloud-us.svg` | `ewebdav.pcloud.com` / `webdav.pcloud.com` | ✅ 正常识别 |
| 自定义 WebDAV | `drive-icons/webdav.svg` | 通用兜底 | ✅ 正常 |

---

## 四、Dropbox 根目录列表不显示挂载的共享文件夹

### 4.1 现象描述

在官网可见的 Dropbox 挂载型共享文件夹（team/shared folder mounts）不出现在 Mnemo 的根目录列表中；进入具体路径与搜索不受影响。

### 4.2 根本原因

部分 Dropbox 账号（个人版 + 团队挂载组合）在 `include_mounted_folders=true` 时会对正常的 `/files/list_folder` 请求返回服务端 500。为保住大多数账号的根目录可用性，Mnemo 在 `internal/drive/providers/dropbox/dropbox.go` 中改为 `include_mounted_folders=false`，并顺带关闭 `include_non_downloadable_files`、将单页 limit 提升到 2000（有回归测试 `TestDropboxListUsesConservativeFolderPayload` 锁定请求形状）。

### 4.3 规避与解决方案

1. 需要访问挂载文件夹内容时，使用 Dropbox 官网把该文件夹的**内容**复制/移动到主目录，或在 Mnemo 中通过分享导入/迁移进入；
2. 后续若 Dropbox 服务端修复该 500，可恢复 `include_mounted_folders=true` 并保留回归测试对照。

## 5. 坚果云 WebDAV 可以删除内容，却无法删除整个文件夹

**请勿通过逐个删除子项来测试目录权限。** 这会造成数据丢失，且无法确认父目录能否删除。

- 挂载根目录受保护。最外层同步文件夹被拒绝时，可按[坚果云官方说明](https://help.jianguoyun.com/?p=1391)在网页端管理。仅凭子项能删除，无法判定整个文件夹的权限。
- 普通子目录被拒绝时，请核对目录权限。收到 HTTP 423 时先解除文件占用。收到 HTTP 207 时可能已有部分内容被删除，请先刷新核对。
- 本地模拟覆盖了上述响应。实际限制取决于账号权限和服务器回执，详见 [WebDAV 说明](providers/webdav.md)。
