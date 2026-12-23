package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"mnemo-go/internal/drive"
)

// ExportFile 只向用户指定的新文件写入经过确认的导出内容。
func (a *App) ExportFile(userID, driveID, fileID, format string) (string, error) {
	ctx, ok := a.wailsContext()
	if !ok {
		return "", errors.New("桌面窗口未初始化")
	}
	f, err := drive.GetFileFreshContext(ctx, userID, driveID, fileID)
	if err != nil {
		return "", err
	}
	if f == nil || f.FileID != fileID || !slices.Contains(f.ExportFormats, format) {
		return "", errors.New("当前文档不支持此导出格式")
	}
	name := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, f.Name)
	extension := "." + format
	if !strings.EqualFold(filepath.Ext(name), extension) {
		name += extension
	}
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		Title: "导出文档到新文件", DefaultFilename: name,
		Filters: []runtime.FileFilter{{DisplayName: strings.ToUpper(format), Pattern: "*" + extension}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(path), extension) {
		path += extension
	}
	data, err := drive.ExportFile(ctx, userID, driveID, fileID, format)
	if err != nil {
		return "", err
	}
	if err := writeExportFile(path, data); err != nil {
		return "", err
	}
	return path, nil
}

func writeExportFile(path string, data []byte) error {
	if len(data) == 0 {
		return errors.New("导出结果为空")
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return errors.New("文件已存在，请选择其他文件名")
	}
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// 只清理本次独占创建的未完成副本。
		_ = os.Remove(path)
	}
	return err
}
