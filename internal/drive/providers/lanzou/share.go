package lanzou

import (
	"context"
	"errors"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

// CreateShare ports apiLanzouShareCreate: a share covers exactly one file
// (task 22) or folder (task 18), falling back between kinds.
func (d *Driver) CreateShare(ctx context.Context, c drive.Context, params drive.ShareParams) (*model.ShareItem, error) {
	if len(params.FileIDs) != 1 {
		return nil, errors.New("蓝奏分享一次只能选择一个文件或文件夹")
	}
	if strings.TrimSpace(params.Password) != "" {
		return nil, errors.New("蓝奏分享提取码由服务端生成，暂不支持自定义")
	}
	var info map[string]any
	var err error
	if len(params.FileRefs) == 1 && params.FileRefs[0].IsDir != nil {
		info, err = d.fileShare(ctx, c, params.FileIDs[0], *params.FileRefs[0].IsDir)
	} else {
		info, err = d.fileShare(ctx, c, params.FileIDs[0], false)
		if (err == nil || !errors.Is(err, drive.ErrUnauthorized)) && fidOf(info) == "" {
			if dirInfo, dirErr := d.fileShare(ctx, c, params.FileIDs[0], true); dirErr == nil && fidOf(dirInfo) != "" {
				info, err = dirInfo, nil
			} else if err == nil {
				err = dirErr
			}
		}
	}
	if err != nil && fidOf(info) == "" {
		return nil, err
	}
	fid := fidOf(info)
	pwd := strOf(firstOf(info, "pwd"))
	base := strOf(firstOf(info, "isnewd"))
	if base == "" {
		base = LANZOU_DEFAULT.ShareURL
	}
	base = strings.TrimSuffix(base, "/")
	if fid == "" {
		return nil, errors.New("创建分享失败")
	}
	shareName := params.ShareName
	if shareName == "" {
		shareName = "蓝奏分享"
	}
	return &model.ShareItem{
		AccountID:   c.UserID,
		DriveID:     c.DriveID,
		ShareID:     fid,
		ShareURL:    base + "/" + fid,
		SharePwd:    pwd,
		ShareName:   shareName,
		SharePolicy: "public",
		FileID:      params.FileIDs[0],
		FileIDList:  params.FileIDs,
		Icon:        "iconwenjian",
	}, nil
}

func fidOf(info map[string]any) string {
	if info == nil {
		return ""
	}
	return strOf(firstOf(info, "f_id", "fid"))
}
