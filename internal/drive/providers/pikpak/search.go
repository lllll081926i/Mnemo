package pikpak

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func (*Driver) AccountCapabilities(drive.Context) drive.AccountCapabilitySnapshot {
	return drive.AccountCapabilitySnapshot{States: map[string]model.CapabilityState{
		"search": {State: "conditional", Reason: "按文件名开头在线搜索，名称中间的文字可能只匹配缓存。"},
	}}
}

func (d *Driver) Search(ctx context.Context, c drive.Context, keyword string) ([]model.File, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, errors.New("请输入文件名开头的文字")
	}
	filters, err := json.Marshal(map[string]any{
		"name":    map[string]string{"prefix": keyword},
		"trashed": map[string]bool{"eq": false},
	})
	if err != nil {
		return nil, err
	}
	var result []model.File
	err = d.withClient(ctx, c, func(cl *client) error {
		result = nil
		q := url.Values{"limit": {"100"}, "filters": {string(filters)}}
		seen := map[string]bool{}
		ids := map[string]bool{}
		for page := 0; page < 100; page++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var resp listResp
			if err := cl.get(ctx, "/drive/v1/files", q, &resp); err != nil {
				return err
			}
			for i := range resp.Files {
				item := &resp.Files[i]
				if item.Trashed || (item.Phase != "" && item.Phase != "PHASE_TYPE_COMPLETE") {
					continue
				}
				if item.ID == "" || item.Name == "" {
					return errors.New("PikPak 搜索返回的文件标识或名称为空")
				}
				if ids[item.ID] {
					continue
				}
				ids[item.ID] = true
				result = append(result, mapFile(item, c.DriveID, rootID(item.ParentID)))
			}
			next := resp.NextPageToken
			if next == "" {
				return nil
			}
			if seen[next] {
				return errors.New("PikPak 搜索返回重复分页标记")
			}
			seen[next] = true
			q.Set("page_token", next)
		}
		return errors.New("PikPak 搜索结果超过 100 页，请缩小搜索范围")
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
