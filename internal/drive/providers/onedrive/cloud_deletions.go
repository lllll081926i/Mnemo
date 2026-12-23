package onedrive

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

// Graph 只在个人版按 ID 读取时支持 includeDeletedItems。
func (*Driver) CheckDeletedItem(ctx context.Context, c drive.Context, id string) (*model.File, error) {
	if c.Token == nil || c.Token.ProviderDriveType != "personal" {
		return nil, drive.NotSupported("仅个人版支持按 ID 核对已删除文件")
	}
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	var item struct {
		Item
		Deleted *struct{ State string } `json:"deleted"`
	}
	path := "/me/drive/items/" + url.PathEscape(id) + "?includeDeletedItems=true&$select=id,name,size,deleted,parentReference,folder,file"
	if err = cl.getJSON(ctx, path, &item); err != nil {
		var failure *graphAPIError
		if errors.As(err, &failure) && failure.StatusCode == 404 {
			return nil, nil
		}
		return nil, err
	}
	if item.ID != id || item.Name == "" || item.Deleted == nil || item.Deleted.State != "" && !strings.EqualFold(item.Deleted.State, "deleted") && !strings.EqualFold(item.Deleted.State, "softDeleted") {
		return nil, nil
	}
	parent := ""
	if item.ParentReference != nil {
		if item.ParentReference.DriveID != "" && item.ParentReference.DriveID != model.StripDriveID(providerID, c.DriveID) {
			return nil, errors.New("云端删除记录不属于当前空间")
		}
		parent = item.ParentReference.ID
	}
	f := mapItem(&item.Item, c.DriveID, parent)
	return &f, nil
}
