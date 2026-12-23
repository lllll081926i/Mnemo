package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

type FileVersion struct {
	ID       string `json:"id"`
	Modified int64  `json:"modified"`
	Size     int64  `json:"size"`
	Deleted  bool   `json:"deleted"`
	Current  bool   `json:"current"`
}

type VersionDriver interface {
	ListVersions(context.Context, Context, string) ([]FileVersion, error)
	WriteVersion(context.Context, Context, string, string, io.Writer) error
}

func FileVersions(ctx context.Context, userID, driveID, id string) (versions []FileVersion, err error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("缺少网盘文件 ID")
	}
	d, c, err := driverAndCtx(userID, driveID)
	if err != nil {
		return nil, err
	}
	v, ok := d.(VersionDriver)
	if !ok || !d.Capabilities().Versions {
		return nil, ErrNotImplemented
	}
	defer func() { err = withTokenPersist(err, c) }()
	versions, err = v.ListVersions(ctx, c, id)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, version := range versions {
		if strings.TrimSpace(version.ID) == "" || seen[version.ID] || version.Size < 0 {
			return nil, errors.New("无法确认历史版本身份或大小")
		}
		seen[version.ID] = true
	}
	return versions, nil
}

func WriteFileVersion(ctx context.Context, userID, driveID, id, versionID string, out io.Writer) (err error) {
	versions, err := FileVersions(ctx, userID, driveID, id)
	if err != nil {
		return err
	}
	for _, version := range versions {
		if version.ID != versionID || version.Deleted || version.Current {
			continue
		}
		d, c, err := driverAndCtx(userID, driveID)
		if err != nil {
			return err
		}
		v, ok := d.(VersionDriver)
		if !ok {
			return ErrNotImplemented
		}
		w := &versionWriter{out: out, remaining: version.Size}
		if err := withTokenPersist(v.WriteVersion(ctx, c, id, versionID, w), c); err != nil {
			return err
		}
		if w.remaining != 0 {
			return fmt.Errorf("版本下载不完整，还缺少 %d 字节", w.remaining)
		}
		return ctx.Err()
	}
	return errors.New("该版本不可另存，请刷新版本列表")
}

type versionWriter struct {
	out       io.Writer
	remaining int64
}

func (w *versionWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("文件超过历史版本记录的大小")
	}
	n, err := w.out.Write(p)
	w.remaining -= int64(n)
	return n, err
}
