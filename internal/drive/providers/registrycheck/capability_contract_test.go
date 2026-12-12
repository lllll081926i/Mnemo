package registrycheck

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	_ "mnemo-go/internal/drive/providers"
)

// capabilityDocPaths 是描述能力的文档，用于核对文档与代码是否漂移。
var capabilityDocPaths = []string{
	"../../../../docs/PROVIDER_GUIDE.md",
	"../../../../docs/PROVIDER_STATUS.md",
	"../../../../docs/ARCHITECTURE.md",
}

// TestCapabilityOverrideKeysAreAllHandled 锁定 NewCapabilities 的 overrides 键映射。
//
// 缺口会让注册层静默忽略该键：provider 用 "localDeletionHistory": true 声明，
// 能力位永远不会被置位，且没有任何编译或运行时错误。
func TestCapabilityOverrideKeysAreAllHandled(t *testing.T) {
	// 从 struct 的 json tag 推导合法键，避免手工维护对照表。
	tags := map[string]bool{}
	for _, key := range capabilityJSONBoolKeys(t) {
		tags[key] = true
	}
	cases := capabilitySwitchKeys(t)

	for key := range tags {
		if !cases[key] {
			t.Errorf("能力位 %q 有 json tag 但 NewCapabilities 的 switch 没有对应 case；"+
				"通过 overrides 声明该键会被静默忽略", key)
		}
	}
	for key := range cases {
		if !tags[key] {
			t.Errorf("NewCapabilities 处理了 %q，但 Capabilities struct 没有同名 bool 字段", key)
		}
	}
}

// TestProviderOverrideKeysAreValid 逐盘检查 provider 实际写入的 overrides 键。
//
// 手工在 provider 里拼 map[string]bool 时容易写错键名（拼写错误同样静默失效）。
func TestProviderOverrideKeysAreValid(t *testing.T) {
	valid := map[string]bool{}
	for _, key := range capabilityJSONBoolKeys(t) {
		valid[key] = true
	}
	for key := range capabilitySwitchKeys(t) {
		valid[key] = true
	}

	usages := providerOverrideKeys(t)
	keys := make([]string, 0, len(usages))
	for key := range usages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !valid[key] {
			t.Errorf("provider %s 使用了未知能力键 %q；该键会被 NewCapabilities 静默忽略",
				strings.Join(usages[key], ", "), key)
		}
	}
}

// TestLocalDeletionHistoryIsReachable 是该能力位的回归测试。
//
// OneDrive 通过 extra 函数直接赋值才生效；注册层 overrides 路径曾缺失，
// 使 CapabilitiesForAccount 的按账号快照无法复现同一能力。
func TestLocalDeletionHistoryIsReachable(t *testing.T) {
	caps := drive.NewCapabilities("probe", map[string]bool{"localDeletionHistory": true}, nil)
	if !caps.LocalDeletionHistory {
		t.Fatal("NewCapabilities 无法通过 overrides 开启 localDeletionHistory；" +
			"声明该键的 provider 会得到静默失效的能力位")
	}
	if got := drive.RegistryCaps("onedrive"); !got.LocalDeletionHistory {
		t.Fatal("OneDrive 的 localDeletionHistory 未登记到注册表；" +
			"应用到账号级的快照会丢失该能力")
	}
}

// capabilityJSONBoolKeys 解析 Capabilities struct 的 bool 字段 json tag。
func capabilityJSONBoolKeys(t *testing.T) []string {
	t.Helper()
	source, err := os.ReadFile("../../../../internal/drive/capabilities.go")
	if err != nil {
		t.Fatalf("读取 capabilities.go 失败: %v", err)
	}
	text := string(source)
	start := strings.Index(text, "type Capabilities struct {")
	if start < 0 {
		t.Fatal("capabilities.go 中找不到 Capabilities struct")
	}
	end := strings.Index(text[start:], "\n}")
	if end < 0 {
		t.Fatal("Capabilities struct 未闭合")
	}
	block := text[start : start+end]
	pattern := regexp.MustCompile(`([A-Z]\w+)\s+bool\s+` + "`" + `json:"([a-zA-Z]+)"` + "`")
	var keys []string
	for _, match := range pattern.FindAllStringSubmatch(block, -1) {
		keys = append(keys, match[2])
	}
	if len(keys) == 0 {
		t.Fatal("未能从 Capabilities struct 解析出任何 bool 字段")
	}
	sort.Strings(keys)
	return keys
}

// capabilitySwitchKeys 解析 NewCapabilities 中 overrides 的 case 分支。
func capabilitySwitchKeys(t *testing.T) map[string]bool {
	t.Helper()
	source, err := os.ReadFile("../../../../internal/drive/capabilities.go")
	if err != nil {
		t.Fatalf("读取 capabilities.go 失败: %v", err)
	}
	keys := map[string]bool{}
	for _, match := range regexp.MustCompile(`case "([a-zA-Z]+)":`).FindAllStringSubmatch(string(source), -1) {
		keys[match[1]] = true
	}
	if len(keys) == 0 {
		t.Fatal("未能在 capabilities.go 中找到任何 case 分支")
	}
	return keys
}

// providerOverrideKeys 收集各 provider 源码里 Overrides 字面量使用的键。
//
// 解析对象是 map[string]bool{...} 初始化表达式，不做 Go AST 分析：
// 目的只是捕捉拼写错误与已删除的键名。
func providerOverrideKeys(t *testing.T) map[string][]string {
	t.Helper()
	pattern := regexp.MustCompile(`Overrides:\s*map\[string\]bool\{([^}]*)\}`)
	keyPattern := regexp.MustCompile(`"([a-zA-Z]+)"\s*:`)
	usages := map[string][]string{}
	for _, provider := range drive.All() {
		id := provider.ID
		files, err := os.ReadDir("../../../../internal/drive/providers/" + id)
		if err != nil {
			continue
		}
		for _, entry := range files {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			source, err := os.ReadFile("../../../../internal/drive/providers/" + id + "/" + name)
			if err != nil {
				t.Fatalf("读取 %s/%s 失败: %v", id, name, err)
			}
			for _, block := range pattern.FindAllStringSubmatch(string(source), -1) {
				for _, key := range keyPattern.FindAllStringSubmatch(block[1], -1) {
					usages[key[1]] = append(usages[key[1]], id)
				}
			}
		}
	}
	for key := range usages {
		sort.Strings(usages[key])
		usages[key] = dedupeStrings(usages[key])
	}
	return usages
}

func dedupeStrings(values []string) []string {
	out := values[:0]
	var last string
	for index, value := range values {
		if index == 0 || value != last {
			out = append(out, value)
			last = value
		}
	}
	return out
}

// TestDocsDoNotClaimRemovedCapabilities 防止文档重新写入已删除的能力位语义。
//
// encryption（加密文件名/加密流）已不在范围内：能力位仍存在于结构体中以兼容
// 旧存档，但没有任何 provider 开启，也不应有文档以肯定句式宣称支持。
func TestDocsDoNotClaimRemovedCapabilities(t *testing.T) {
	// 否定句式（“已移除”“不再支持”）合法；只有肯定宣称才是缺陷。
	negations := []string{"已移除", "不再支持", "不支持", "已删除", "不再提供"}
	claims := []string{"支持加密文件名", "加密文件名功能", "支持加密流"}
	for _, path := range capabilityDocPaths {
		source, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				t.Errorf("文档 %s 不存在；更新后请同步此检查的路径列表", path)
				continue
			}
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(source), "\n") {
			if !containsAny(line, claims) {
				continue
			}
			if containsAny(line, negations) {
				continue
			}
			t.Errorf("%s 以肯定句式描述已移除的加密文件名功能: %s", path, strings.TrimSpace(line))
		}
	}
	for _, registration := range drive.All() {
		if registration.Caps.Encryption {
			t.Errorf("%s 开启了 encryption 能力位，但该功能已移除", registration.ID)
		}
	}
}

func containsAny(line string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(line, needle) {
			return true
		}
	}
	return false
}
