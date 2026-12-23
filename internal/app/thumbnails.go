package app

import (
	"context"
	"time"

	"mnemo-go/internal/drive"
)

// FileThumbnails 只为界面可见的文件读取缩略图。
func (a *App) FileThumbnails(userID, driveID string, revisions map[string]string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(a.appContext(), 15*time.Second)
	defer cancel()
	return drive.FileThumbnails(ctx, userID, driveID, revisions)
}
