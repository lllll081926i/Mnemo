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
	var candidates []string
	for next != "" {
		if !trustedGraphURL(next) || seen[next] || len(seen) >= 100 {
			return "", false, errors.New("OneDrive 增量分页无效")
		}
		seen[next] = true
		var page struct {
			Value []struct {
				ID      string
				Deleted *struct{ State string }
			}
			Next  string `json:"@odata.nextLink"`
			Delta string `json:"@odata.deltaLink"`
		}
		err = cl.getJSON(ctx, next, &page)
		if isGraphAuthenticationFailure(err) {
			cl, err = refreshedClientAfterGraphAuthFailure(ctx, c, err)
			if err == nil {
				err = cl.getJSON(ctx, next, &page)
			}
		}
		if err != nil {
			return "", false, err
		}
		changed = changed || len(page.Value) > 0
		if cursor != "" && c.Token.ProviderDriveType == "personal" {
			for _, item := range page.Value {
				if item.ID != "" && item.Deleted != nil && item.Deleted.State != "hardDeleted" {
					candidates = append(candidates, item.ID)
					if len(candidates) > 20 {
						candidates = candidates[1:]
					}
				}
			}
		}
		if page.Next == "" && trustedGraphURL(page.Delta) {
			drive.ObserveDeletedIDs(ctx, candidates)
			return page.Delta, cursor != "" && changed, nil
		}
		next = page.Next
	}
	return "", false, errors.New("OneDrive 未返回增量游标")
}
