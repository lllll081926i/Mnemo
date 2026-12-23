package dropbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mnemo-go/internal/drive"
	"net/http"
	"strings"
	"time"
)

func (d *Driver) ListVersions(ctx context.Context, c drive.Context, id string) ([]drive.FileVersion, error) {
	if !strings.HasPrefix(id, "id:") {
		return nil, errors.New("Dropbox 需要稳定的文件 ID，请刷新目录")
	}
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	var list struct {
		IsDeleted bool `json:"is_deleted"`
		Entries   []struct {
			ID             string
			Rev            string
			Size           *int64
			ServerModified string `json:"server_modified"`
		}
	}
	if err := cl.rpc(ctx, "/files/list_revisions", map[string]any{"path": id, "mode": "id", "limit": 100}, &list); err != nil {
		return nil, err
	}
	if list.Entries == nil {
		return nil, errors.New("Dropbox 未返回版本列表")
	}
	var result []drive.FileVersion
	for i, m := range list.Entries {
		if m.ID != id || m.Rev == "" || m.Size == nil {
			return nil, errors.New("Dropbox 修订记录不属于该文件或缺少修订号")
		}
		t, err := time.Parse(time.RFC3339, m.ServerModified)
		if err != nil {
			return nil, err
		}
		result = append(result, drive.FileVersion{ID: m.Rev, Size: *m.Size, Modified: t.Unix(), Current: i == 0 && !list.IsDeleted})
	}
	return result, nil
}

func (d *Driver) WriteVersion(ctx context.Context, c drive.Context, id, rev string, out io.Writer) error {
	cl, err := clientOf(c)
	if err != nil {
		return err
	}
	arg, err := json.Marshal(map[string]string{"path": "rev:" + rev})
	if err != nil {
		return err
	}
	cl.http.HTTP.Timeout = 0
	resp, err := cl.http.Do(ctx, http.MethodPost, contentHost+"/files/download", map[string]string{"Authorization": "Bearer " + cl.token, "Dropbox-API-Arg": string(arg)}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Dropbox 历史版本读取失败，HTTP %d", resp.StatusCode)
	}
	var meta Metadata
	if json.Unmarshal([]byte(resp.Header.Get("Dropbox-API-Result")), &meta) != nil || meta.ID != id || meta.Rev != rev {
		return errors.New("Dropbox 版本回执不匹配")
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
