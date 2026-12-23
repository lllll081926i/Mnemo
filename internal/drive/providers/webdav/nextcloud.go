package webdav

import (
	"context"
	"errors"
	"path"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

func (d *Driver) Search(ctx context.Context, c drive.Context, keyword string) ([]model.File, error) {
	client, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	if !c.Token.Conn.DAVSearch {
		return nil, drive.NotSupported("search")
	}
	items, err := client.NextcloudSearch(ctx, keyword)
	if err != nil {
		return nil, err
	}
	files := make([]model.File, 0, len(items))
	for _, entry := range items {
		f := driveutil.NewFile(c.DriveID, entry.Path, parentPath(entry.Path), entry.Name, entry.IsDir, entry.Size, entry.Modified.Unix())
		f.Path = entry.Path
		files = append(files, f)
	}
	return files, nil
}

func (d *Driver) ListTrash(ctx context.Context, c drive.Context, _ *drive.ListOptions) ([]model.File, error) {
	client, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	if !c.Token.Conn.DAVTrash {
		return nil, drive.NotSupported("trashView")
	}
	items, err := client.NextcloudTrash(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]model.File, 0, len(items))
	for _, entry := range items {
		files = append(files, driveutil.NewFile(c.DriveID, "trash:"+entry.Path, "trash", entry.Name, entry.IsDir, entry.Size, entry.Modified.Unix()))
	}
	return files, nil
}

func (d *Driver) CreateShare(ctx context.Context, c drive.Context, params drive.ShareParams) (*model.ShareItem, error) {
	client, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	if !c.Token.Conn.DAVPublicShare {
		return nil, drive.NotSupported("createShare")
	}
	if len(params.FileIDs) != 1 {
		return nil, errors.New("Nextcloud 每次只能分享一个文件或目录")
	}
	id := params.FileIDs[0]
	shareID, link, err := client.ShareNextcloud(ctx, id, params.Password, params.Expiration)
	if err != nil {
		return nil, err
	}
	name := params.ShareName
	if name == "" {
		name = path.Base(id)
	}
	return &model.ShareItem{
		AccountID: c.UserID, DriveID: c.DriveID, FileID: id, FileIDList: params.FileIDs,
		ShareName: name, ShareID: shareID, ShareURL: link, SharePwd: params.Password, Expiration: params.Expiration, SharePolicy: "public",
	}, nil
}
