package transfer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"mnemo-go/internal/model"
	"mnemo-go/internal/transfer/dlengine"
)

// 与最终文件同盘，保证下载引擎可以原子提交。目录名不含用户文件名。
func downloadWorkBase(t *model.DownloadTask) string {
	key := sha256.Sum256([]byte(t.ID))
	return filepath.Join(filepath.Dir(t.LocalPath), fmt.Sprintf(".mnemo-%x", key[:12]), "data")
}

func ownsDownloadWork(dir, id string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || id == "" {
		return false
	}
	owner, err := os.ReadFile(filepath.Join(dir, "owner"))
	return err == nil && string(owner) == id
}

func (m *Manager) prepareDownloadWork(t *model.DownloadTask, resource string) error {
	base := downloadWorkBase(t)
	dir := filepath.Dir(base)
	err := os.Mkdir(dir, 0700)
	if errors.Is(err, os.ErrExist) {
		if !ownsDownloadWork(dir, t.ID) {
			return errors.New("下载临时目录已被占用，请核对下载位置")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "owner"), []byte(t.ID), 0600); err != nil {
		return err
	}
	// 旧版断点只在资源身份、大小和任务归属均明确时迁移。绝不清理相邻同名文件。
	if resource == "" {
		return nil
	}
	if _, ok := dlengine.OwnedCheckpointProgress(t.LocalPath, resource); !ok {
		return nil
	}
	m.targetMu.Lock()
	defer m.targetMu.Unlock()
	for _, suffix := range []string{".part", ".state.json"} {
		path := t.LocalPath + suffix
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return nil
		}
		m.mu.Lock()
		claimed := false
		for _, other := range m.tasks {
			if sameDownloadPath(other.LocalPath, path) {
				claimed = true
				break
			}
		}
		m.mu.Unlock()
		if claimed {
			return nil
		}
	}
	if err := os.Rename(t.LocalPath+".part", base+".part"); err != nil {
		return fmt.Errorf("迁移旧下载断点失败：%w", err)
	}
	if err := os.Rename(t.LocalPath+".state.json", base+".state.json"); err != nil {
		return fmt.Errorf("迁移旧下载记录失败：%w", err)
	}
	return nil
}

func removeDownloadTemp(t *model.DownloadTask) {
	if t == nil || t.IsDir || t.LocalPath == "" {
		return
	}
	base := downloadWorkBase(t)
	dir := filepath.Dir(base)
	if !ownsDownloadWork(dir, t.ID) {
		return
	}
	// 仅清理本任务创建的固定文件，保留目录内的其他文件。
	_ = os.Remove(base + ".part")
	_ = os.Remove(base + ".state.json")
	_ = os.Remove(filepath.Join(dir, "owner"))
	_ = os.Remove(dir)
}
