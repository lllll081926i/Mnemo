package drive

import (
	"context"
	"encoding/json"
	"errors"
)

// ThumbnailDriver 按文件版本批量读取缩略图。单个文件不可用时省略该项。
type ThumbnailDriver interface {
	Thumbnails(context.Context, Context, map[string]string) (map[string]string, error)
}

// ThumbnailSource 仅向界面传递文件身份，远端请求由账号对应的适配器发出。
func ThumbnailSource(c Context, id, revision string) string {
	if c.UserID == "" || c.DriveID == "" || id == "" || revision == "" {
		return ""
	}
	key, _ := json.Marshal([]string{c.UserID, c.DriveID, id, revision})
	return "mnemo-thumbnail:" + string(key)
}

func FileThumbnails(ctx context.Context, userID, driveID string, revisions map[string]string) (result map[string]string, err error) {
	if len(revisions) == 0 || len(revisions) > 25 {
		return nil, errors.New("每次可读取 1 至 25 张缩略图")
	}
	d, c, err := driverAndCtx(userID, driveID)
	if err != nil {
		return nil, err
	}
	reader, ok := d.(ThumbnailDriver)
	if !ok {
		return nil, ErrNotImplemented
	}
	defer func() { err = withTokenPersist(err, c) }()
	return reader.Thumbnails(ctx, c, revisions)
}
