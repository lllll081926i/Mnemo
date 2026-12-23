package aliopen

import (
	"context"
	"errors"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

// 资源盘和备份盘必须在各自的根目录内回收，禁止缺少空间标识时回退到默认盘。
func (*Driver) ManagedTrashRoot(ctx context.Context, c drive.Context, id string) (string, error) {
	ref := parseRef(id)
	if ref.FID == "" || ref.FID == "root" || wrapRef(ref.Scope, ref.FID) != id {
		return "", errors.New("不能回收盘根或缺少空间标识的项目")
	}
	cl, err := clientOfContext(ctx, c)
	if err != nil {
		return "", err
	}
	if ref.Scope == ScopeBackup && cl.session.BackupDriveID == "" && cl.session.ResourceDriveID == "" {
		if err := cl.ensureDrive(ctx); err != nil {
			return "", err
		}
	}
	if cl.scopedDriveID(ref.Scope) == "" || ref.Scope == ScopeResource && cl.session.ResourceDriveID == "" ||
		ref.Scope == ScopeBackup && cl.session.BackupDriveID == "" && cl.session.DriveID == cl.session.ResourceDriveID {
		return "", errors.New("阿里云盘空间身份无法确认")
	}
	return wrapRef(ref.Scope, "root"), nil
}

func (d *Driver) ManagedTrashMkdir(ctx context.Context, c drive.Context, root, name string) (string, error) {
	result, err := d.Mkdir(ctx, c, root, name)
	if err != nil {
		return "", err
	}
	if result.Error != "" {
		return "", errors.New(result.Error)
	}
	if result.FileID == "" || result.FileID == "root" {
		return "", errors.New("新建回收站没有返回目录 ID")
	}
	return wrapRef(parseRef(root).Scope, result.FileID), nil
}

func (*Driver) ManagedTrashItem(ctx context.Context, c drive.Context, id string) (*model.File, error) {
	ref := parseRef(id)
	cl, err := clientOfContext(ctx, c)
	if err != nil {
		return nil, err
	}
	raw, err := cl.Detail(ctx, ref.Scope, ref.FID)
	if err != nil {
		return nil, err
	}
	if raw.FileID != ref.FID || raw.ParentFileID == "" || raw.Name == "" || raw.Type != "folder" && raw.Type != "file" {
		return nil, errors.New("阿里云盘未返回完整文件身份和父目录")
	}
	file := mapFile(raw, c.DriveID, raw.ParentFileID, string(ref.Scope))
	return &file, nil
}

func (*Driver) ManagedTrashMove(ctx context.Context, c drive.Context, id, target string) error {
	ref, to := parseRef(id), parseRef(target)
	if ref.Scope != to.Scope || wrapRef(to.Scope, to.FID) != target {
		return errors.New("禁止跨空间移动回收站项目")
	}
	cl, err := clientOfContext(ctx, c)
	if err != nil {
		return err
	}
	return cl.apiPost(ctx, "/adrive/v1.0/openFile/move", map[string]any{
		"file_id": ref.FID, "drive_id": cl.scopedDriveID(ref.Scope), "to_parent_file_id": to.FID, "check_name_mode": "refuse",
	}, nil)
}
