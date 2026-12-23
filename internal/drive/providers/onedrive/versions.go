package onedrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/netx"
	"net/http"
	"net/url"
	"time"
)

func (d *Driver) ListVersions(ctx context.Context, c drive.Context, id string) ([]drive.FileVersion, error) {
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	next := "/me/drive/items/" + url.PathEscape(id) + "/versions"
	seen := map[string]bool{}
	var result []drive.FileVersion
	for next != "" {
		if seen[next] || len(seen) >= 200 {
			return nil, errors.New("OneDrive 版本列表分页重复")
		}
		seen[next] = true
		var page struct {
			Value []struct {
				ID                   string
				LastModifiedDateTime time.Time
				Size                 *int64
			}
			Next string `json:"@odata.nextLink"`
		}
		if err := cl.getJSON(ctx, next, &page); err != nil {
			return nil, err
		}
		if page.Value == nil {
			return nil, errors.New("OneDrive 未返回版本列表")
		}
		for _, item := range page.Value {
			if item.Size == nil || item.ID == "" {
				return nil, errors.New("OneDrive 版本信息不完整")
			}
			result = append(result, drive.FileVersion{ID: item.ID, Modified: item.LastModifiedDateTime.Unix(), Size: *item.Size, Current: len(result) == 0})
		}
		next = page.Next
	}
	return result, nil
}

func (d *Driver) WriteVersion(ctx context.Context, c drive.Context, id, version string, out io.Writer) error {
	cl, err := clientOf(c)
	if err != nil {
		return err
	}
	path := graphHost + "/me/drive/items/" + url.PathEscape(id) + "/versions/" + url.PathEscape(version) + "/content"
	cl.http.HTTP.Timeout = 0
	resp, err := cl.http.Do(ctx, http.MethodGet, path, cl.headers(nil), nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusFound {
		target, err := resp.Location()
		resp.Body.Close()
		if err != nil || target.Scheme != "https" || target.Host == "" {
			return errors.New("OneDrive 未返回有效下载地址")
		}
		resp, err = netx.NewClient(0).Do(ctx, http.MethodGet, target.String(), nil, nil)
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OneDrive 历史版本读取失败，HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
