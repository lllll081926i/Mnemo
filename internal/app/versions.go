package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/transfer/dlengine"
)

func (a *App) ListFileVersions(userID, driveID, fileID string) ([]drive.FileVersion, error) {
	return drive.FileVersions(a.appContext(), userID, driveID, fileID)
}

func (a *App) SaveFileVersion(userID, driveID, fileID, versionID, name string) (string, error) {
	ctx, ok := a.wailsContext()
	if !ok {
		return "", errors.New("应用窗口尚未启动")
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "<>:\"|?*") || name == "." {
		name = "文件"
	}
	ext := filepath.Ext(name)
	target, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: "另存历史版本", DefaultFilename: strings.TrimSuffix(name, ext) + "-历史版本" + ext})
	if err != nil || target == "" {
		return "", err
	}
	err = saveVersionToNewFile(target, func(w io.Writer) error {
		return drive.WriteFileVersion(a.appContext(), userID, driveID, fileID, versionID, w)
	})
	if err != nil {
		return "", err
	}
	return target, nil
}

func saveVersionToNewFile(target string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".mnemo-version-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = dlengine.MoveDownloadFile(f.Name(), target); errors.Is(err, os.ErrExist) {
		return errors.New("文件已存在，请换一个文件名")
	}
	return err
}
