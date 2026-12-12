# AGENTS.md — Mnemo-Go

## Product

**Mnemo-Go** is a free multi-cloud desktop file manager built with Go + Wails v2.
Mythology: Mnemosyne — memory.

Default login provider: **PikPak** (`frontend/src/components/LoginModal.vue` 回退值)。

## 不可从代码推出的判断约定

以下四条无法由类型、测试或 linter 判定，是唯一需要保留的指令：

1. **新增网盘不改中央分支。** 新盘 = 新包 `internal/drive/providers/<id>/`；在 `init()` 里 `drive.Register(...)`，再在 `providers/all.go` 加 blank import。UI 与传输层只走 `drive/ops`，不写 `if provider == …`。
2. **能力位必须与实现同时成立。** 声明了能力位却返回 `ErrNotImplemented`、或实现了适配器却未开能力位，都算缺陷。`internal/drive/providers/registrycheck` 已自动校验：分享/收藏/离线/冷启动四类适配器一致性、`Capabilities` 字段与 `NewCapabilities` 键映射、provider 使用的 overrides 键、provider 文档与能力矩阵覆盖。新增可比对适配器时扩展该包，不要只在文档里描述。
3. **不确定的远端提交结果只能是"未完成"。** 缺少目标文件 ID、缺少可确认的资源身份、或无法读回凭据时，保留来源并报错；不得用同名、占位大小 0、旧缓存或过期链接推断成功。
4. **外部服务的行为限制不是实现缺陷。** 风控、限流、验证码、运营商封锁属于环境事实：记录到 `docs/KNOWN_ISSUES.md` 的现象与规避方式，不要为此改协议或加伪重试。

## 文档维护约定

- 命令、目录清单、能力矩阵、版本号等事实一律以代码与测试为准；文档只写在代码里读不出来的信息（历史成因、外部限制、取舍理由）。
- `registrycheck` 的 `docs_contract_test.go` 会校验：维护性文档的相对链接、以反引号标注的仓库路径、每个已注册 provider 的说明文档与能力矩阵登记、以及已删除目录的残留引用。改文档后跑 `go test ./internal/drive/providers/registrycheck/`。
- 修改代码时同步删除文档中因此失效的句子，而不是在旁边新增一段说明。

## Secrets

OAuth client_id 等从 `config.LoadSecrets(dataDir)` 读取（`internal/config`）。OneDrive/Dropbox 的 OAuth PKCE 在各 provider 的 `auth.go` 实现，本地回调监听 `127.0.0.1:0` 随机端口。
