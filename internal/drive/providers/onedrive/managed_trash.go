package onedrive

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func (*Driver) ManagedTrashRoot(ctx context.Context, c drive.Context, id string) (string, error) {
	cl, err := clientOf(c)
	if err != nil {
		return "", err
	}
	root, err := cl.Detail(ctx, RootID)
	if isGraphAuthenticationFailure(err) {
		cl, err = refreshedClientAfterGraphAuthFailure(ctx, c, err)
		if err == nil {
			root, err = cl.Detail(ctx, RootID)
		}
	}
	if err != nil {
		return "", err
	}
	if root.ID == "" || root.Folder == nil || id == root.ID || id == RootID || id == "" {
		return "", errors.New("无法确认 OneDrive 根目录或选中了根目录")
	}
	return root.ID, nil
}

func (*Driver) ManagedTrashMkdir(ctx context.Context, c drive.Context, root, name string) (string, error) {
	cl, err := clientOf(c)
	if err != nil {
		return "", err
	}
	var item Item
	err = cl.jsonDo(ctx, http.MethodPost, "/me/drive/items/"+url.PathEscape(root)+"/children", map[string]any{
		"name": name, "folder": map[string]any{}, "@microsoft.graph.conflictBehavior": "fail",
	}, &item)
	return item.ID, err
}

func (*Driver) ManagedTrashItem(ctx context.Context, c drive.Context, id string) (*model.File, error) {
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	raw, err := cl.Detail(ctx, id)
	if isGraphAuthenticationFailure(err) {
		cl, err = refreshedClientAfterGraphAuthFailure(ctx, c, err)
		if err == nil {
			raw, err = cl.Detail(ctx, id)
		}
	}
	if err != nil {
		return nil, err
	}
	if raw.ID != id || raw.ParentReference == nil || raw.ParentReference.ID == "" || raw.Name == "" || raw.Folder == nil && raw.File == nil ||
		raw.ParentReference.DriveID != "" && raw.ParentReference.DriveID != model.StripDriveID(providerID, c.DriveID) {
		return nil, errors.New("OneDrive 文件身份或所属空间无法确认")
	}
	file := mapItem(raw, c.DriveID, raw.ParentReference.ID)
	return &file, nil
}

func (*Driver) ManagedTrashMove(ctx context.Context, c drive.Context, id, target string) error {
	cl, err := clientOf(c)
	if err != nil {
		return err
	}
	return cl.jsonDo(ctx, http.MethodPatch, "/me/drive/items/"+url.PathEscape(id), map[string]any{
		"parentReference": map[string]string{"id": target}, "@microsoft.graph.conflictBehavior": "fail",
	}, nil)
}
