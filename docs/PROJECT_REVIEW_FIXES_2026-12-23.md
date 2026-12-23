# Mnemo-Go 项目审查整改与验收记录

2026-12-23 · Windows x64 · 审查基线 `c0c95b6` · 验证版源码 `b988af1`

**原报告的 40 项问题均已修改，14 个网盘均有功能增强或结果核验改进。** 本地 Go 测试、前端 428 项测试、分轮复测的 46 个浏览器场景和 Windows 打包均通过。本轮没有登录真实网盘。服务商线上授权、套餐和原生窗口行为仍需分别验收。

[原始审查、截图与联网调研](file:///D:/Code/Mnemo/Mnemo-Go/docs/PROJECT_REVIEW_2026-12-23.html) · [网盘能力矩阵](file:///D:/Code/Mnemo/Mnemo-Go/docs/PROVIDER_STATUS.md) · [Windows 验证版](file:///D:/Code/Mnemo/Mnemo-Go/build/bin/review-20261223/Mnemo.exe)

## 使用前须知

- **同步删除**只对已有配对依据的文件生效。预览会列出删除方向。出现涉及已修改副本的删除冲突时，自动任务暂停，等待人工确认。
- **待核对**表示网盘可能已接收文件。先打开目标目录确认，避免重复上传、复制或转存。移除账号时仍保留待核对的转存记录。
- **旧任务**可能没有保存原始上传根目录。已经解析过的此类任务仍沿用已记录的目标，无法追溯原始路径。新任务保存原始目标，重试时逐层核验。
- **历史版本**以另存新文件的方式读取。OneDrive 和 Dropbox 在文件页活动时通常每 90 秒检查变化。收到提示后可刷新目录，应用不会据此自动移动或删除文件。
- **已发生的损失**无法通过本次修复逆转。本次没有自动恢复旧文件、批量重试旧任务或更改真实网盘内容。

## 逐项核对

编号、优先级和现象沿用原报告。提交列列出主要修改，可用 `git show` 加提交号查看。应在完整验证版源码上运行测试。

| 编号 | 优先级 | 原现象 | 修改后行为 | 主要提交 |
|---|---|---|---|---|
| 01 | P0 | 清理下载记录会删除其他已下载的文件 | 完成任务只清记录。未完成任务按 ID 隔离断点，核对旧断点归属，提交成品时禁止覆盖已有文件。 | `2d0f315` `536598a` |
| 02 | P0 | 仅上传模式会把网盘独有文件当成已从本地删除 | 仅传播已配对文件的删除。目标独有文件继续保留，已改副本转冲突。 | `f097d20` `cd7eafe` |
| 03 | P0 | 同步预览写着“无删除操作”，执行却删除网盘文件 | 预览和执行解析同一组最终动作。列出删除方向和数量，执行前再次确认，自动任务遇到会删除改动副本的冲突时暂停。 | `f097d20` `cd7eafe` |
| 04 | P1 | Shift 多选后排序，勾选项比实际操作目标少 | 按文件 ID 固定区间选中结果，重排后勾选、选中数和操作目标一致。 | `35cb084` |
| 05 | P1 | 右击目录树中的一个目录，会连带处理主列表多选项 | 目录树菜单只操作右击节点。文件列表菜单独立处理多选。 | `35cb084` |
| 06 | P1 | 上传目录改名后，后续文件可能写到旧目录 | 复用上传目录前核验名称和父目录。恢复时从原始目标逐层定位，重名无法区分时停止。 | `2d0f315` `92d2a11` |
| 07 | P1 | 蓝奏云回执没有目标文件 ID，仍显示上传完成 | 要求唯一数字文件 ID，并读回目标目录。无法确认时保留来源，任务显示待核对。 | `2d0f315` `eeb6723` |
| 08 | P1 | 单向同步可能漏掉同一秒的等长修改 | 比较配对基线、本地纳秒时间及可用的远端 ID、哈希。无法确定归属的同名文件转冲突。 | `f097d20` `cd7eafe` |
| 09 | P1 | PikPak 和迅雷的冲突即使选网盘优先也无法执行 | 按最终动作校验覆盖能力。PikPak 和迅雷可选网盘优先，仍限制不支持的覆盖上传。 | `f097d20` `cd7eafe` |
| 10 | P2 | 同步重命名识别没有接收到本地校验值 | 对同目录同大小的候选按远端算法计算 MD5、SHA1 或 SHA256，写入前复核，缺少可靠证据时不认定改名。 | `f097d20` `cd7eafe` |
| 11 | P1 | 移除账号后，迟到的刷新结果会把账号重新写回 | 按账号及登录代次更新，移除后和重新登录后都拒绝过期回写。 | `96f6b26` `46e4492` |
| 12 | P1 | 移除账号的确认框漏列两类本地记录 | 列明本机删除记录、已结束和待核对转存记录数量。保留待核对项，分别反馈移除和清理失败。 | `46e4492` |
| 13 | P1 | Dropbox 同盘复制丢弃目标回执，用户无法确认副本身份 | 分别记录来源 ID 和目标 ID，显示实际副本名称。目标身份不足时保留待核对状态。 | `b3acdc7` `e2548d7` |
| 14 | P1 | “暂停全部下载”后，文件夹仍会启动新文件 | 按组暂停文件夹调度，再暂停独立任务，避免继续启动子任务。 | `2d0f315` |
| 15 | P1 | 移除文件夹子任务后，父任务无法正常结束 | 限制单独移除文件夹子任务，保留父任务的完整计数。 | `2d0f315` |
| 16 | P2 | 优先下载的提示承诺暂停其他任务，调度器未兑现 | 仅对独立任务提供优先下载，按实际暂停数量反馈。 | `2d0f315` |
| 17 | P2 | 限流后立即再检查，缓存被当成正常结果 | 限流冷却期间显示可重试时间，保留上次实际检查时间。 | `46e4492` |
| 18 | P2 | S3 的手动检查可能没有验证连接 | S3 手动检查发起只读连接验证，区分连接状态和容量可用性。 | `46e4492` |
| 19 | P2 | 浏览器授权点取消后，旧请求仍可能继续 | 按尝试 ID 取消浏览器授权，停止等待，保存前复核尝试是否有效。 | `46e4492` |
| 20 | P1 | 刷新账号资料会中断当前文件操作 | 资料刷新保留选择、搜索和弹窗。切换账号、空间或根目录时重置。 | `35cb084` `46e4492` |
| 21 | P1 | 切换账号后读取失败，回收站仍显示上个账号的记录 | 切换账号先清空回收站，隔离迟到响应。读失败时显示当前账号错误。 | `35cb084` |
| 22 | P1 | 双栏对比会漏掉同名但 ID 不同的文件 | 按名称分组并保留每个文件 ID。重名项标记待核对，禁用自动补齐。 | `35cb084` |
| 23 | P2 | 双栏对比按钮会把不可复制的方向也算入数量 | 分别统计两个方向可复制的条目，零项方向不可点。筛选后提示隐藏的选中项。 | `35cb084` |
| 24 | P2 | 自动同步开关能点亮，实际仍为手动触发 | 间隔为零时保持手动，启用前引导设置正间隔，显示预计下次执行时间。 | `f097d20` `cd7eafe` |
| 25 | P2 | 同步配置读失败时显示“还没有同步任务” | 区分空列表与读取失败。首次失败可重试，再次加载失败时标明正在展示上次结果。 | `f097d20` `cd7eafe` |
| 26 | P2 | 回收站里可对刚离开的目录新建文件夹 | 新建文件夹统一校验当前视图和写入能力，拦截回收站等非目录入口。 | `35cb084` |
| 27 | P2 | 刚移入回收站的条目会被隐藏 | 按来源视图限定移除标记，刚删除的文件可以立即在回收站显示。 | `35cb084` |
| 28 | P2 | 原地还原失败后，刷新抹掉错误提示 | 将还原错误与列表状态分开，刷新后仍能看到原因，可关闭提示或从记录再次操作。 | `35cb084` |
| 29 | P2 | 从搜索打开文件夹，面包屑会指向错误的父目录 | 保留返回搜索的入口。无法确认完整祖先路径时展示搜索来源，禁用复制不完整路径。 | `35cb084` |
| 30 | P2 | 分享导入提示去左侧登录，页面却没有账号栏 | 从导入弹窗直接添加支持导入的账号，返回时保留已输入的链接。 | `f34fc01` `46e4492` |
| 31 | P2 | 设置保存失败后，开关仍显示未保存的值 | 保存失败时恢复已保存的值，避免旧响应回滚新操作。 | `f34fc01` |
| 32 | P2 | 在大目录中返回上一级后，焦点落在可见区外 | 统一虚拟列表步长与行高。返回上级时让活动项可见，快速切换视图时保留滚动位置。 | `35cb084` `6b0018b` `f34fc01` |
| 33 | P2 | 文档预览隐藏工具栏后，Tab 仍能选中屏幕外按钮 | 文档工具栏配合键盘焦点显示，避免 Tab 进入不可见控件。 | `f34fc01` |
| 34 | P2 | 双栏选择后两侧文件列表错开 40 像素 | 统一双栏选择区高度，单侧选择后两侧文件列表保持对齐。 | `35cb084` `f34fc01` |
| 35 | P2 | 上传列表的待核对行错列，操作提示被截断 | 表头与任务行共用列宽。待核对原因独立换行，优先提供打开目标目录。 | `2d0f315` |
| 36 | P2 | 放大页面后弹窗操作区和窗口关闭按钮越界 | 按可用视口限制弹窗高度，正文滚动，保留底部操作和窗口控制区。 | `f34fc01` |
| 37 | P3 | 主窗口最小宽度下，四个导航名称逐字换行 | 窄窗口下保持导航文字单行，调整搜索区与图标占位。 | `f34fc01` |
| 38 | P3 | 搜索范围在提交之后才清楚 | 入口标明跨盘缓存和当前盘在线搜索。缓存未命中时列出未在线查询的账号，可继续在线搜索。 | `f34fc01` `46e4492` |
| 39 | P3 | 深色模式下，两种主题的预览难以区分 | 从每个主题的颜色变量生成预览，显示普通行和选中行。 | `f34fc01` |
| 40 | P3 | “最小化到托盘”没有说明实际触发动作 | 设置明确为关闭窗口时隐藏到托盘，说明托盘退出方式和系统托盘不可用时的行为。 | `f34fc01` |

另对超过 100 个子项的目录下载默认折叠、分批展示，整组进度和失败筛选仍可用。见 `95e9ecd`。

## 网盘能力与启用条件

点网盘名称查看驱动说明。历史版本校验、桌面接口绑定和能力文档的共同更新见 `b988af1`。

| 网盘 | 本轮变化 | 启用条件与限制 | 主要提交 |
|---|---|---|---|
| [Google Drive](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/gdrive.md) | 普通文件单项复制。文档、表格、演示可分别导出 DOCX、XLSX、PPTX，也可选 PDF。 | 需对象权限。导出上限 10 MB，只写新文件。公共 OAuth 应用可用性另见驱动说明。 | `6b0018b` `0472a6e` |
| [Dropbox](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/dropbox.md) | 网格按可见范围每批最多读取 25 张缩略图，核对复制回执，支持历史版本另存和变化提醒。 | 缩略图不可用时回退图标。可读版本取决于保留规则。 | `b3acdc7` `8312f0e` `46e4492` |
| [OneDrive](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/onedrive.md) | 列出历史版本，按版本另存到本地。通过 delta 提醒云端变化。 | 受租户权限与版本保留规则限制。变化提醒只提示刷新。 | `8312f0e` `46e4492` |
| [S3 兼容存储](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/s3.md) | 只读检查连接，列出对象版本并另存，保留删除标记。 | 服务需支持版本接口。列举和另存分别需要 ListBucketVersions、GetObjectVersion 权限。 | `8312f0e` `46e4492` |
| [WebDAV](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/webdav.md) | 为 Nextcloud 逐项探测文件名搜索、回收站与还原、OCS 只读公开链接。 | 需挂载完整用户文件根。子目录挂载保留通用 WebDAV 行为。 | `2467493` |
| [123 云盘](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/pan123.md) | 提供单文件服务端复制，读回目标目录与详情。 | 需同账号开放平台 Access Token 和有效开发者权益。普通网页登录不开放复制。 | `3033ff4` |
| [阿里云盘 Open](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/aliopen.md) | 视频预览显示可播放的转码画质。 | 取决于账号权益和转码状态。无可用转码时保留原画。 | `7185301` |
| [PikPak](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/pikpak.md) | 增加文件名在线搜索。 | 仅匹配文件名前缀。检索名称中间文字时可使用本机缓存搜索。 | `7185301` |
| [蓝奏优享](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/ilanzou.md) | 按名称分页搜索，按文件或目录创建分享，读回核实创建和取消结果。 | 缺少有效状态时不确认成功。未开启盘内复制。 | `7185301` `839880c` `8f01903` |
| [蓝奏云普通版](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/lanzou.md) | 上传成功后按唯一文件 ID 核验目标目录。 | 回执不完整时保留来源，需先核对目录再决定是否重传。 | `eeb6723` |
| [移动云盘 139](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/pan139.md) | 按群隔离目录，可浏览和下载群文件。 | 配置群标识和对应根目录。群空间只读。 | `859a9a0` `c9ba4db` |
| [天翼云盘](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/pan189.md) | 支持访问码、分享预览和个人云转存，按批次核对结果。 | 只覆盖个人云。家庭云与个人云的权限独立。 | `46b6670` |
| [光鸭云盘](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/guangya.md) | 解析分享目录，用户确认后转存，核对异步任务回执。 | 任务受理后继续核对。缺少逐项目标确认时显示待核对。 | `e3112b8` |
| [迅雷网盘](file:///D:/Code/Mnemo/Mnemo-Go/docs/providers/thunder.md) | 预览分享清单，确认后转存并按目标标识核对。 | 目标映射缺失或相互矛盾时保留待核对状态。 | `9374920` `c9ba4db` |

### 原调研中仍保留的候选能力

| 候选 | 本轮决定 | 开放前需要核实 |
|---|---|---|
| 普通蓝奏云自定义提取码 | 保留现有分享行为 | 设置操作是否修改已发出的链接，能否准确读回分享对象及提取码状态 |
| 天翼家庭云与个人云跨空间另存 | 本次只开放个人云分享转存 | 不同空间的读写权限、套餐限制和独立目标回执 |
| 123 云盘离线任务 | 本次只增加条件式复制 | 独立授权、任务查询和最终目标文件核验 |

## 验证记录

| 检查 | 结果 | 可复查材料 |
|---|---|---|
| Go 全量测试 | `go test -count=1 ./...` 通过 | [同步安全场景](file:///D:/Code/Mnemo/Mnemo-Go/internal/e2e/sync_safety_test.go)、[断点隔离](file:///D:/Code/Mnemo/Mnemo-Go/internal/transfer/download_work_test.go)、[上传回执](file:///D:/Code/Mnemo/Mnemo-Go/internal/transfer/upload_receipt_test.go)、[账号生命周期](file:///D:/Code/Mnemo/Mnemo-Go/internal/app/account_lifecycle_test.go) |
| 静态检查、编译、驱动契约 | `go vet ./...`、`go build ./...`、`go test ./internal/drive/providers/registrycheck/` 通过 | [驱动能力检查](file:///D:/Code/Mnemo/Mnemo-Go/internal/drive/providers/registrycheck/check_test.go)、[文档契约](file:///D:/Code/Mnemo/Mnemo-Go/internal/drive/providers/registrycheck/docs_contract_test.go) |
| 前端单元测试与构建 | `npm.cmd --prefix frontend test` 通过 47 个文件共 428 项。`npm.cmd --prefix frontend run build` 通过 | [交互回归](file:///D:/Code/Mnemo/Mnemo-Go/frontend/src/components/interaction.test.js)、[同步页](file:///D:/Code/Mnemo/Mnemo-Go/frontend/src/views/SyncView.test.js)、[目录对比](file:///D:/Code/Mnemo/Mnemo-Go/frontend/src/dir-compare.test.js) |
| 浏览器 | 本机 Edge、Playwright、隔离的 Wails 模拟接口。分轮复测共 46 项通过，已核对各场景通过记录 | [工作区场景](file:///D:/Code/Mnemo/Mnemo-Go/frontend/workspace.browser.cjs)、[文档滚动](file:///D:/Code/Mnemo/Mnemo-Go/frontend/document-scroll.browser.cjs)、[登录方式](file:///D:/Code/Mnemo/Mnemo-Go/frontend/login-methods.browser.cjs) |
| Windows 验证版 | 从隔离源码目录使用已构建前端和已生成绑定，执行 `wails build -s -m -skipbindings -o Mnemo.exe` 成功 | 33,165,824 字节。未签名、未发布。保留现有程序与数据目录 |

**补测**使用原报告数据。刷新账号后排序与区间选择保持一致。双栏对比保留 3 个重名项，禁止自动复制这些项。双向可复制数量为 1 和 0，筛选显示隐藏项提示。仅有 WebDAV 账号时，从分享导入可打开阿里云盘 Open 登录，按 Esc 返回导入弹窗。以上补测未计入 46 项。

**实测边界**涵盖 1024 至 1440 像素窗口及浏览器缩放布局。150% 使用 CSS zoom。未实测 Windows 原生 125% 和 150% DPI、托盘和真实 OAuth 回调。未启动验证版读写原有账号。未运行 Go 竞态检测。Linux 和 macOS 仅交叉编译了下载引擎。

**验证版 SHA-256**

`7B28CC7DEC5EC3C527BFA1AAAC30564A6967876245187B6681F19247F40DB868`

### 浏览器通过场景索引

以下是通过记录中的原始名称，便于按名称定位场景。

- `ACCESSIBILITY`、`ACCOUNT_ORDER`、`ASS`、`AUDIO_PREVIEW`、`BASE`
- `COLUMNS_KEYBOARD`、`DIALOG_LAYOUT`、`DOCUMENT`、`DOCX_PREVIEW`、`FILE_KEYS`
- `FILE_PREVIEW`、`FILE_SCROLL`、`GLOBAL_SEARCH`、`IMAGE_FILMSTRIP`、`IMAGE_GESTURES`
- `IMAGE_TRANSITION`、`KEYBOARD`、`LAYOUT_REGRESSION`、`LOGIN`、`MODAL_STACK`
- `PAGE_MOTION`、`PAN_TOOLBAR`、`PDF_PREVIEW`、`PERFORMANCE`、`POPUP_PLACEMENT`
- `PPTX_PREVIEW`、`QUICK_OPEN`、`RAIL_DRAG_SCROLL`、`RAIL_MOTION`、`RAIL_SCROLL`
- `RENAME_PREVIEW`、`SELECT_MOTION`、`SETTINGS_SCROLL`、`SHARE_IMPORT`、`SPREADSHEET_PREVIEW`
- `STARTUP`、`SYNC_LIFECYCLE`、`SYNC_PREVIEW`、`TASK_ISSUE`、`TEXT_PREVIEW`
- `THEME`、`TRANSFER_FOLDER`、`TRANSFER_MIGRATE`、`TRANSFER_OFFLINE`、`TRANSFER_UPLOAD`
- `VIDEO_CONTROLS`
