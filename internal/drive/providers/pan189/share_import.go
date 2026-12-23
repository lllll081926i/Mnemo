package pan189

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

type shareFile struct {
	ID   listEntryID `json:"id"`
	Name string      `json:"name"`
	Size int64       `json:"size"`
	MD5  string      `json:"md5"`
}

func (d *Driver) readShare(ctx context.Context, c drive.Context, action string, query map[string]string, out any) error {
	raw, err := d.request(ctx, c, webURL+"/api/open/share/"+action+".action", reqOptions{query: query, family: boolPtr(false)})
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (d *Driver) ImportShareSession(ctx context.Context, c drive.Context, link, password string) (*drive.ShareImportSession, error) {
	u, err := driveutil.ParseShareURL(link, "cloud.189.cn")
	if err != nil {
		return nil, err
	}
	code, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/t/")
	if !ok {
		code = u.Query().Get("code")
	}
	if strings.TrimSpace(code) == "" || strings.Contains(code, "/") {
		return nil, errors.New("天翼云盘分享链接无效")
	}
	if password == "" {
		password = u.Query().Get("accessCode")
	}
	var info struct {
		ID     json.RawMessage `json:"shareId"`
		FileID listEntryID     `json:"fileId"`
		Mode   json.RawMessage `json:"shareMode"`
		Folder json.RawMessage `json:"isFolder"`
	}
	if err := d.readShare(ctx, c, "getShareInfoByCodeV2", map[string]string{"shareCode": code}, &info); err != nil {
		return nil, err
	}
	mode := rawIDString(info.Mode)
	id := rawIDString(info.ID)
	if mode == "1" {
		if password == "" {
			return nil, errors.New("请填写天翼云盘分享访问码")
		}
		var checked struct {
			ID listEntryID `json:"shareId"`
		}
		if err := d.readShare(ctx, c, "checkAccessCode", map[string]string{"shareCode": code, "accessCode": password, "uuid": randomRequestID()}, &checked); err != nil {
			return nil, err
		}
		id = string(checked.ID)
	}
	if id == "" || id == "0" || mode == "" || info.FileID == "" {
		return nil, errors.New("天翼云盘未返回有效的分享标识，请检查链接和访问码")
	}
	folder := strings.Trim(string(info.Folder), "\"")
	switch folder {
	case "true", "1":
		folder = "true"
	case "false", "0":
		folder = "false"
	default:
		return nil, errors.New("天翼云盘分享对象类型不明确")
	}
	s := &drive.ShareImportSession{Provider: model.ProviderPan189, ShareID: id, ShareURL: link, RootFileID: string(info.FileID), Extra: map[string]string{}}
	query := map[string]string{"shareId": id, "fileId": s.RootFileID, "shareMode": mode, "accessCode": password, "isFolder": folder, "orderBy": "lastOpTime", "descending": "true", "pageSize": "100"}
	seen := map[string]bool{}
	for page := 1; page <= 100; page++ {
		query["pageNum"] = strconv.Itoa(page)
		var resp struct {
			List *struct {
				Folders []shareFile `json:"folderList"`
				Files   []shareFile `json:"fileList"`
				Count   *int        `json:"count"`
			} `json:"fileListAO"`
		}
		if err := d.readShare(ctx, c, "listShareDir", query, &resp); err != nil {
			return nil, err
		}
		if resp.List == nil {
			return nil, errors.New("天翼云盘未返回分享文件列表")
		}
		list := resp.List
		for i, group := range [][]shareFile{list.Folders, list.Files} {
			for _, f := range group {
				fid := string(f.ID)
				if fid == "" || f.Name == "" || seen[fid] {
					return nil, errors.New("天翼分享对象缺少名称或标识，或存在重复标识")
				}
				seen[fid] = true
				s.Files = append(s.Files, drive.ShareImportFile{FileID: fid, Name: f.Name, Size: f.Size, IsDir: i == 0})
				if f.MD5 != "" {
					s.Extra[fid] = f.MD5
				}
			}
		}
		got := len(list.Folders) + len(list.Files)
		if list.Count != nil && len(s.Files) < *list.Count {
			if got == 0 {
				return nil, errors.New("天翼分享提前返回空页")
			}
			continue
		}
		if got < 100 {
			return s, nil
		}
	}
	return nil, errors.New("天翼分享超过 100 页，无法确认完整清单")
}

func (*Driver) ValidateShareSession(s *drive.ShareImportSession) error {
	if s == nil || s.Provider != model.ProviderPan189 || s.ShareID == "" || s.RootFileID == "" {
		return errors.New("天翼分享会话不完整，请重新解析")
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
	space, target := pan189SpaceID(parent)
	if space != spacePersonal || target == "" {
		return nil, errors.New("天翼分享只能转存到个人云目录")
	}
	selected := map[string]drive.ShareImportFile{}
	for _, f := range s.Files {
		selected[f.FileID] = f
	}
	type taskItem struct {
		fileRefItem
		MD5 string `json:"md5,omitempty"`
	}
	tasks := make([]taskItem, 0, len(ids))
	for _, id := range ids {
		file, found := selected[id]
		if !found || file.Name == "" {
			return nil, errors.New("天翼分享对象重复或不属于当前分享")
		}
		delete(selected, id)
		ref := fileRefItem{FileID: id, FileName: file.Name}
		if file.IsDir {
			ref.IsFolder = 1
		}
		tasks = append(tasks, taskItem{ref, s.Extra[id]})
	}
	if len(tasks) == 0 {
		return nil, errors.New("请选择转存项目")
	}
	payload, err := json.Marshal(tasks)
	if err != nil {
		return nil, err
	}
	raw, err := d.request(ctx, c, webURL+"/api/open/batch/createBatchTask.action", reqOptions{method: "POST", family: boolPtr(false), form: map[string]string{
		"taskInfos": string(payload), "type": "SHARE_SAVE", "targetFolderId": target, "shareId": s.ShareID,
	}})
	if err != nil {
		return nil, err
	}
	var resp struct {
		TaskID listEntryID `json:"taskId"`
	}
	if json.Unmarshal(raw, &resp) != nil || resp.TaskID == "" {
		return nil, errors.New("天翼云盘未返回转存任务 ID，请先核对目标目录")
	}
	items := make([]model.ShareImportItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, model.ShareImportItem{SourceID: id, TaskID: string(resp.TaskID), Status: "submitted"})
	}
	return items, nil
}

func (d *Driver) VerifyShareReceipt(ctx context.Context, c drive.Context, items []model.ShareImportItem) ([]model.ShareImportItem, error) {
	if len(items) == 0 || items[0].TaskID == "" {
		return items, nil
	}
	task := items[0].TaskID
	for _, item := range items {
		if item.TaskID != task {
			return nil, errors.New("天翼回执包含不同任务")
		}
	}
	raw, err := d.request(ctx, c, webURL+"/api/open/batch/checkBatchTask.action", reqOptions{method: "POST", family: boolPtr(false), form: map[string]string{"type": "SHARE_SAVE", "taskId": task}})
	if err != nil {
		return nil, err
	}
	var resp struct {
		ID     listEntryID `json:"taskId"`
		Status *int        `json:"taskStatus"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Status == nil || resp.ID != "" && string(resp.ID) != task {
		return nil, errors.New("天翼转存任务状态缺失或任务 ID 不符")
	}
	// 冲突和批次结束都不能证明每个目标已转存。禁止自动处理冲突或重复提交。
	result := append([]model.ShareImportItem(nil), items...)
	if *resp.Status == 2 || *resp.Status == 4 {
		for i := range result {
			result[i].Status = "unknown"
		}
	}
	return result, nil
}
