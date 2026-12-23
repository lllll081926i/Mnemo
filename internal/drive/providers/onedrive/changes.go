package onedrive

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
	next := cursor
	if next == "" {
		next = graphHost + "/me/drive/root/delta?token=latest"
	}
	seen := map[string]bool{}
	changed := false
	for next != "" {
		if !trustedGraphURL(next) || seen[next] || len(seen) >= 100 {
			return "", false, errors.New("OneDrive 增量分页无效")
		}
		seen[next] = true
		var page struct {
			Value []struct{ ID string }
			Next  string `json:"@odata.nextLink"`
			Delta string `json:"@odata.deltaLink"`
		}
		if err := cl.getJSON(ctx, next, &page); err != nil {
			return "", false, err
		}
		changed = changed || len(page.Value) > 0
		if page.Next == "" && trustedGraphURL(page.Delta) {
			return page.Delta, cursor != "" && changed, nil
		}
		next = page.Next
	}
	return "", false, errors.New("OneDrive 未返回增量游标")
}
