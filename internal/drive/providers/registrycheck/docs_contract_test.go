package registrycheck

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
)

// repoRoot 是文档检查的基准目录。registrycheck 位于 internal/drive/providers/，
// 需上溯四级到仓库根。
const repoRoot = "../../../../"

// historicalDocPrefixes 是历次审计快照所在目录。
//
// 这些文件是特定提交时点的记录，描述的是当时存在的文件与已删除的模块。
// 要求它们指向当前代码会让历史记录失真，因此不参与路径存在性检查，
// 但仍参与链接语法检查。
var historicalDocPrefixes = []string{
	"docs/releases/",
	"docs/specs/",
}

// historicalDocSuffixes 是带日期戳的审计/评审快照。
var historicalDocSuffixes = []string{
	"_AUDIT_", "_REVIEW_", "AUDIT_FULL_", "AUDIT_REMAINDER_", "RELEASE_AUDIT_",
	"PROJECT_AUDIT_", "PROJECT_REVIEW_", "APP_REVIEW_", "PR_1_REVIEW_",
	"INTEGRATION_PLAN", "INTEGRATION_REVIEW", "RENEWAL_PLAN", "MIGRATION_PROGRESS",
	"FEATURE_ROADMAP", "UPLOAD_REVIEW", "ACCOUNT_ORDER_FIX",
}

// capabilityDocFiles 是 agent 与开发者会直接阅读的维护性文档。
var capabilityDocFiles = []string{
	"AGENTS.md",
	"README.md",
	"DESIGN.md",
	"docs/ARCHITECTURE.md",
	"docs/DESIGN.md",
	"docs/PROVIDER_GUIDE.md",
	"docs/PROVIDER_STATUS.md",
	"docs/KNOWN_ISSUES.md",
	"docs/SUPPLY_CHAIN.md",
}

// TestMaintainedDocsRelativeLinksResolve 检查维护性文档的相对链接。
func TestMaintainedDocsRelativeLinksResolve(t *testing.T) {
	linkPattern := regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	for _, path := range capabilityDocFiles {
		full := filepath.Join(repoRoot, path)
		source, err := os.ReadFile(full)
		if err != nil {
			t.Errorf("维护性文档 %s 无法读取: %v", path, err)
			continue
		}
		for _, match := range linkPattern.FindAllStringSubmatch(string(source), -1) {
			target := match[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") {
				continue
			}
			targetPath := strings.SplitN(target, "#", 2)[0]
			if targetPath == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(full), targetPath)
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s 的相对链接无法解析: %s", path, target)
			}
		}
	}
}

// TestMaintainedDocsPathReferencesExist 检查维护性文档中以反引号标注的仓库路径。
//
// 只检查显式带顶层目录前缀的路径（internal/、frontend/、docs/、tools/、build/、.github/），
// 避免把裸文件名与示例片段当成真实路径。
func TestMaintainedDocsPathReferencesExist(t *testing.T) {
	pathPattern := regexp.MustCompile("`((?:internal|frontend|docs|tools|build|\\.github)/[A-Za-z0-9_./\\-]+)`")
	for _, path := range capabilityDocFiles {
		full := filepath.Join(repoRoot, path)
		source, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		for _, match := range pathPattern.FindAllStringSubmatch(string(source), -1) {
			reference := match[1]
			if strings.Contains(reference, "<") || strings.Contains(reference, ">") {
				continue
			}
			// 构建产物目录由 .gitignore 忽略，干净 CI 检出环境不存在。
			if strings.HasPrefix(reference, "build/bin/") || reference == "build/bin" ||
				strings.HasPrefix(reference, "frontend/dist/") || reference == "frontend/dist" {
				continue
			}
			candidates := []string{
				filepath.Join(repoRoot, reference),
				filepath.Join(filepath.Dir(full), reference),
			}
			found := false
			for _, candidate := range candidates {
				if _, err := os.Stat(candidate); err == nil {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s 引用了不存在的仓库路径: %s", path, reference)
			}
		}
	}
}

// TestEveryProviderHasDoc 确保新增网盘不会漏写说明文档。
func TestEveryProviderHasDoc(t *testing.T) {
	var ids []string
	for _, registration := range drive.All() {
		ids = append(ids, registration.ID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		path := filepath.Join(repoRoot, "docs", "providers", id+".md")
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			t.Errorf("provider %s 缺少说明文档 docs/providers/%s.md", id, id)
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("读取 docs/providers/%s.md 失败: %v", id, err)
			continue
		}
		if len(strings.TrimSpace(string(source))) < 200 {
			t.Errorf("docs/providers/%s.md 内容过短，无法说明该网的实现边界与验收状态", id)
		}
	}
}

// TestProviderDocsHaveNoOrphan 确保删除 provider 后不会留下孤立文档。
func TestProviderDocsHaveNoOrphan(t *testing.T) {
	registered := map[string]bool{}
	for _, registration := range drive.All() {
		registered[registration.ID] = true
	}
	entries, err := os.ReadDir(filepath.Join(repoRoot, "docs", "providers"))
	if err != nil {
		t.Fatalf("读取 docs/providers 失败: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".md") {
			continue
		}
		id := strings.TrimSuffix(name, ".md")
		if !registered[id] {
			t.Errorf("docs/providers/%s 对应的 provider 未注册；删除驱动后应同步删除该文档", name)
		}
	}
}

// TestProviderStatusMatrixCoversAllProviders 检查能力矩阵未遗漏新盘。
//
// PROVIDER_STATUS.md 是人工维护的逐盘矩阵；新增 provider 时必须在此登记，
// 否则用户与 agent 会得到不完整的能力视图。
func TestProviderStatusMatrixCoversAllProviders(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(repoRoot, "docs", "PROVIDER_STATUS.md"))
	if err != nil {
		t.Fatalf("读取 docs/PROVIDER_STATUS.md 失败: %v", err)
	}
	text := string(source)
	for _, registration := range drive.All() {
		if !strings.Contains(text, "| "+registration.ID+" |") {
			t.Errorf("docs/PROVIDER_STATUS.md 未登记 provider %s", registration.ID)
		}
	}
}

// isHistoricalDoc 判断文档是否为特定时点的历史快照。
func isHistoricalDoc(path string) bool {
	normalized := filepath.ToSlash(path)
	for _, prefix := range historicalDocPrefixes {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	base := filepath.Base(normalized)
	for _, suffix := range historicalDocSuffixes {
		if strings.Contains(base, suffix) {
			return true
		}
	}
	// 未跟踪的报告是外部生成的历史材料，不作为维护目标。
	return strings.HasSuffix(base, "审计报告.md")
}

// TestNoDocReferencesDeletedDirectories 检查维护性文档不再引用已删除的目录。
//
// 旧版 TS 前端（../Mnemo/src）已不在工作区，任何继续引用它的流程说明都会误导执行者。
func TestNoDocReferencesDeletedDirectories(t *testing.T) {
	patterns := []struct {
		needle string
		reason string
	}{
		{"../Mnemo/src", "旧版 TS 前端目录已不在工作区"},
		{"frontend/src/motion/", "前端未使用 motion 目录"},
	}
	entries := collectMarkdown(t)
	for _, path := range entries {
		if isHistoricalDoc(path) {
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, pattern := range patterns {
			if strings.Contains(string(source), pattern.needle) {
				t.Errorf("%s 引用了 %s（%s）", filepath.ToSlash(path), pattern.needle, pattern.reason)
			}
		}
	}
}

// collectMarkdown 收集仓库内全部 Markdown 文件（绝对路径）。
func collectMarkdown(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			switch name {
			case ".git", "node_modules", "dist", ".trash":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".md") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}
