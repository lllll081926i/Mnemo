package dropbox

import (
	"context"
	"errors"
	"mnemo-go/internal/drive"
)

func (d *Driver) CheckChanges(ctx context.Context, c drive.Context, cursor string) (string, bool, error) {
	cl, err := clientOf(c)
	if err != nil {
		return "", false, err
	}
	if cursor == "" {
		var page listFolderResp
		err = cl.rpc(ctx, "/files/list_folder/get_latest_cursor", map[string]any{"path": "", "recursive": true, "include_deleted": true}, &page)
		return page.Cursor, false, err
	}
	changed := false
	seen := map[string]bool{}
	for len(seen) < 100 {
		if seen[cursor] || cursor == "" {
			break
		}
		seen[cursor] = true
		var page listFolderResp
		if err := cl.rpc(ctx, "/files/list_folder/continue", map[string]string{"cursor": cursor}, &page); err != nil {
			return "", false, err
		}
		changed = changed || len(page.Entries) > 0
		if !page.HasMore {
			return page.Cursor, changed, nil
		}
		cursor = page.Cursor
	}
	return "", false, errors.New("Dropbox 增量分页无效")
}
