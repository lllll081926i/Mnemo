package thunder

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

type sharedFiles struct {
	Files  []file `json:"files"`
	Next   string `json:"next_page_token"`
	Status string `json:"share_status"`
	Token  string `json:"pass_code_token"`
	Info   struct {
		Token string `json:"pass_code_token"`
	} `json:"share_info"`
}

func (*Driver) ImportShareSession(ctx context.Context, account drive.Context, link, password string) (*drive.ShareImportSession, error) {
	u, err := driveutil.ParseShareURL(link, "pan.xunlei.com")
	if err != nil {
		return nil, err
	}
	id, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/s/")
	if !ok || strings.TrimSpace(id) == "" || strings.Contains(id, "/") {
		return nil, errors.New("迅雷分享链接无效")
	}
	if password == "" {
		password = u.Query().Get("pwd")
	}
	if password == "" {
		password = u.Query().Get("pass_code")
	}
	result := &drive.ShareImportSession{Provider: model.ProviderThunder, ShareURL: link, ShareID: id}
	err = withClient(ctx, account, func(cl *client) error {
		query := url.Values{"share_id": {id}, "pass_code": {password}, "limit": {"100"}, "scene": {"NORMAL"}, "thumbnail_size": {"SIZE_MEDIUM"}, "space": {""}}
		seen := map[string]bool{}
		ids := map[string]bool{}
		for page := 0; page < 100; page++ {
			var resp struct {
				sharedFiles
				Data *sharedFiles `json:"data"`
			}
			if err := cl.request(ctx, http.MethodGet, "/share?"+query.Encode(), nil, &resp); err != nil {
				return err
			}
			data := resp.sharedFiles
			if data.Files == nil && resp.Data != nil {
				data = *resp.Data
			}
			if data.Status != "" && data.Status != "OK" {
				return errors.New("迅雷分享已失效或不可访问，请核对链接和提取码")
			}
			if data.Files == nil {
				return errors.New("迅雷未返回分享目录，请检查访问权限")
			}
			if data.Token == "" {
				data.Token = data.Info.Token
			}
			if data.Token != "" {
				result.PassCodeToken = data.Token
				query.Set("pass_code_token", data.Token)
			}
			for _, f := range data.Files {
				if f.ID == "" || f.Name == "" || ids[f.ID] || f.Trashed {
					return errors.New("迅雷分享文件标识无效或重复")
				}
				ids[f.ID] = true
				result.Files = append(result.Files, drive.ShareImportFile{FileID: f.ID, Name: f.Name, Size: int64(f.Size), IsDir: f.Kind == "drive#folder"})
			}
			if data.Next == "" {
				return nil
			}
			if seen[data.Next] || len(data.Files) == 0 {
				return errors.New("迅雷分享分页未继续前进")
			}
			seen[data.Next] = true
			query.Set("page_token", data.Next)
		}
		return errors.New("迅雷分享超过 100 页，请缩小分享范围")
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (*Driver) ValidateShareSession(s *drive.ShareImportSession) error {
	if s == nil || s.Provider != model.ProviderThunder || s.ShareID == "" || s.PassCodeToken == "" {
		return errors.New("迅雷未返回转存凭据，请重新解析分享")
	}
	return nil
}

type restoreResponse struct {
	ID        string          `json:"id"`
	TaskID    string          `json:"task_id"`
	RestoreID string          `json:"restore_task_id"`
	Phase     string          `json:"phase"`
	Status    string          `json:"restore_status"`
	Trace     json.RawMessage `json:"trace_file_ids"`
	Restored  json.RawMessage `json:"restore_file_ids"`
	FileID    string          `json:"file_id"`
}

func (r restoreResponse) taskID() string {
	if r.RestoreID != "" {
		return r.RestoreID
	}
	if r.TaskID != "" {
		return r.TaskID
	}
	return r.ID
}

func restoreMap(raw json.RawMessage) map[string]string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	var ids map[string]json.RawMessage
	if json.Unmarshal(raw, &ids) != nil {
		return nil
	}
	out := map[string]string{}
	for source, value := range ids {
		var one string
		if json.Unmarshal(value, &one) != nil {
			var group []string
			if json.Unmarshal(value, &group) != nil || len(group) != 1 {
				continue
			}
			one = group[0]
		}
		if strings.HasPrefix(one, "[") || strings.HasPrefix(one, "{") {
			continue
		}
		out[source] = strings.TrimSpace(one)
	}
	return out
}

func (r restoreResponse) apply(items []model.ShareImportItem) {
	mapping := restoreMap(r.Trace)
	if len(mapping) == 0 {
		mapping = restoreMap(r.Restored)
	}
	phase := r.Status
	if phase == "" {
		phase = r.Phase
	}
	counts := map[string]int{}
	sources := map[string]bool{}
	for i, item := range items {
		sources[item.SourceID] = true
		target := mapping[item.SourceID]
		if len(mapping) == 0 && len(items) == 1 {
			target = strings.TrimSpace(r.FileID)
		}
		counts[target]++
		// 缺失的新回执不能沿用旧目标。前后映射矛盾时保留待核对状态。
		if item.TargetID != "" && item.TargetID != target {
			target = ""
		}
		items[i].TargetID = target
	}
	for i := range items {
		item := &items[i]
		item.Status = "unknown"
		if sources[item.TargetID] || counts[item.TargetID] > 1 {
			item.TargetID = ""
		}
		switch phase {
		case "RESTORE_ERROR", "PHASE_TYPE_ERROR", "ERROR", "FAILED":
			if len(items) == 1 {
				item.Status = "failed"
			}
		case "RESTORE_COMPLETE", "PHASE_TYPE_COMPLETE", "COMPLETE":
			if item.TargetID != "" {
				item.Status = "completed"
			}
		default:
			if item.TaskID != "" {
				item.Status = "submitted"
			}
		}
	}
}

func (d *Driver) SaveShare(ctx context.Context, c drive.Context, s *drive.ShareImportSession, ids []string, parent string) ([]string, error) {
	items, err := d.SaveShareReceipt(ctx, c, s, ids, parent)
	return drive.AcceptedShareIDs(items), err
}

func (d *Driver) SaveShareReceipt(ctx context.Context, c drive.Context, s *drive.ShareImportSession, ids []string, parent string) ([]model.ShareImportItem, error) {
	if err := d.ValidateShareSession(s); err != nil {
		return nil, err
	}
	if err := validateIDs(ids); err != nil {
		return nil, err
	}
	var result restoreResponse
	err := withClient(ctx, c, func(cl *client) error {
		return cl.request(ctx, http.MethodPost, "/share/restore", map[string]any{
			"share_id": s.ShareID, "parent_id": parentID(parent), "file_ids": ids, "ancestor_ids": []string{}, "pass_code_token": s.PassCodeToken, "specify_parent_id": true,
		}, &result)
	})
	if err != nil {
		return nil, err
	}
	items := make([]model.ShareImportItem, len(ids))
	for i, id := range ids {
		items[i] = model.ShareImportItem{SourceID: id, TaskID: result.taskID()}
	}
	result.apply(items)
	for _, item := range items {
		if item.Status == "unknown" && item.TaskID == "" {
			return items, errors.New("迅雷转存结果缺少任务或目标标识，请先核对目标目录")
		}
	}
	return items, nil
}

func (*Driver) VerifyShareReceipt(ctx context.Context, c drive.Context, items []model.ShareImportItem) ([]model.ShareImportItem, error) {
	if len(items) == 0 || items[0].TaskID == "" {
		return items, nil
	}
	task := items[0].TaskID
	for _, item := range items {
		if item.TaskID != task {
			return nil, errors.New("迅雷转存回执包含不同的任务 ID")
		}
	}
	var response restoreResponse
	err := withClient(ctx, c, func(cl *client) error {
		return cl.request(ctx, http.MethodGet, "/tasks/"+url.PathEscape(task), nil, &response)
	})
	if err != nil {
		return nil, err
	}
	if response.taskID() != task {
		return nil, errors.New("迅雷返回的转存任务 ID 不匹配")
	}
	result := append([]model.ShareImportItem(nil), items...)
	response.apply(result)
	return result, nil
}
