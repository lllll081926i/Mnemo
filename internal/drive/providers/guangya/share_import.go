package guangya

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

type importResponse struct {
	Code        *int   `json:"code"`
	Msg         string `json:"msg"`
	AccessToken string `json:"access_token"`
	Data        struct {
		AccessToken string `json:"accessToken"`
		List        []File `json:"list"`
		Cursor      int64  `json:"cursor"`
		More        *bool  `json:"hasMore"`
		TaskID      string `json:"taskId"`
		Status      int    `json:"status"`
		Detail      struct {
			Code int `json:"code"`
		} `json:"detail"`
	} `json:"data"`
}

func (cl *client) importCall(ctx context.Context, action string, body any) (*importResponse, error) {
	var response importResponse
	if err := cl.post(ctx, "/userres/v1/"+action, body, &response); err != nil {
		return nil, err
	}
	if response.Code == nil {
		return nil, errors.New("光鸭转存响应缺少业务状态")
	}
	if *response.Code != 0 {
		return nil, fmt.Errorf("光鸭转存请求失败（%d）：%s", *response.Code, response.Msg)
	}
	return &response, nil
}

func (*Driver) ImportShareSession(ctx context.Context, c drive.Context, link, password string) (*drive.ShareImportSession, error) {
	parsed, err := driveutil.ParseShareURL(link, "guangyapan.com")
	if err != nil {
		return nil, err
	}
	id, ok := strings.CutPrefix(strings.TrimSuffix(parsed.Path, "/"), "/s/")
	if !ok || strings.TrimSpace(id) == "" || strings.Contains(id, "/") {
		return nil, errors.New("光鸭分享链接无效")
	}
	if password == "" {
		password = parsed.Query().Get("code")
	}
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	auth, err := cl.importCall(ctx, "get_share_access_token", map[string]string{"shareId": id, "code": password})
	if err != nil {
		return nil, err
	}
	token := auth.Data.AccessToken
	if token == "" {
		token = auth.AccessToken
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("光鸭未返回分享访问凭据，请核对链接和提取码")
	}
	session := &drive.ShareImportSession{Provider: providerID, ShareURL: link, ShareID: id, ShareToken: token}
	body := map[string]any{"pageSize": 100, "accessToken": token, "orderBy": 0, "sortType": 0, "parentId": ""}
	seen := map[int64]bool{}
	ids := map[string]bool{}
	for page := 0; page < 50; page++ {
		res, err := cl.importCall(ctx, "get_share_page_files_list", body)
		if err != nil {
			return nil, err
		}
		data := res.Data
		for _, f := range data.List {
			if f.FileID == "" || f.FileName == "" || ids[f.FileID] {
				return nil, errors.New("光鸭分享文件标识重复或缺失，请重新解析")
			}
			ids[f.FileID] = true
			session.Files = append(session.Files, drive.ShareImportFile{FileID: f.FileID, Name: f.FileName, Size: f.FileSize, IsDir: f.ResType == 2})
		}
		if data.More != nil && *data.More && (data.Cursor <= 0 || len(data.List) == 0) {
			return nil, errors.New("光鸭分享列表缺少下一页标记")
		}
		if len(data.List) == 0 || data.Cursor <= 0 || data.More != nil && !*data.More {
			return session, nil
		}
		if seen[data.Cursor] {
			return nil, errors.New("光鸭分享分页标记重复")
		}
		seen[data.Cursor] = true
		body["cursor"] = data.Cursor
	}
	return nil, errors.New("光鸭分享目录超过 50 页，无法确认完整清单")
}

func (*Driver) ValidateShareSession(s *drive.ShareImportSession) error {
	if s == nil || s.Provider != providerID || s.ShareID == "" || s.ShareToken == "" {
		return errors.New("光鸭分享会话已失效，请重新解析")
	}
	return nil
}

func (d *Driver) SaveShare(ctx context.Context, c drive.Context, s *drive.ShareImportSession, ids []string, parent string) ([]string, error) {
	items, err := d.SaveShareReceipt(ctx, c, s, ids, parent)
	return drive.AcceptedShareIDs(items), err
}

func (d *Driver) SaveShareReceipt(ctx context.Context, c drive.Context, s *drive.ShareImportSession, ids []string, parent string) ([]model.ShareImportItem, error) {
	if err := d.ValidateShareSession(s); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errors.New("请选择光鸭分享文件")
	}
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	response, err := cl.importCall(ctx, "restore_share", map[string]any{"accessToken": s.ShareToken, "fileIds": ids, "parentId": toID(parent)})
	if err != nil {
		return nil, err
	}
	task := strings.TrimSpace(response.Data.TaskID)
	if task == "" {
		return nil, errors.New("光鸭未返回转存任务 ID，请核对目标目录")
	}
	items := make([]model.ShareImportItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, model.ShareImportItem{SourceID: id, TaskID: task, Status: "submitted"})
	}
	return items, nil
}

func (*Driver) VerifyShareReceipt(ctx context.Context, c drive.Context, items []model.ShareImportItem) ([]model.ShareImportItem, error) {
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	result := append([]model.ShareImportItem(nil), items...)
	statuses := map[string]string{}
	for i, item := range result {
		if item.Status == "completed" || item.Status == "failed" || item.TaskID == "" {
			continue
		}
		if _, ok := statuses[item.TaskID]; !ok {
			response, err := cl.importCall(ctx, "get_task_status", map[string]string{"taskId": item.TaskID})
			if err != nil {
				return nil, err
			}
			if response.Data.TaskID != "" && response.Data.TaskID != item.TaskID {
				return nil, errors.New("光鸭返回的转存任务 ID 不匹配")
			}
			// 批次结束不能证明每个目标文件的身份，保留任务 ID 供用户核对。
			state := "unknown"
			if response.Data.Status == 1 && response.Data.Detail.Code == 0 {
				state = "submitted"
			}
			statuses[item.TaskID] = state
		}
		result[i].Status = statuses[item.TaskID]
	}
	return result, nil
}
