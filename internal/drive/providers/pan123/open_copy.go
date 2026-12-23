package pan123

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

const openBase = "https://open-api.123pan.com/api/v1"
const copyRequirement = "123 云盘仅支持复制单个普通文件，请用同一账号的开放平台令牌登录并确认开发者权益有效"

func (*Driver) AccountCapabilities(c drive.Context) drive.AccountCapabilitySnapshot {
	var cred struct {
		End time.Time `json:"developer_end"`
	}
	ok := c.Token != nil && c.Token.OpenAPIAccessToken != "" && c.Token.ProviderAccountID != "" &&
		json.Unmarshal([]byte(c.Token.RefreshToken), &cred) == nil && time.Now().Before(cred.End)
	state := "unsupported"
	if ok {
		state = "conditional"
	}
	return drive.AccountCapabilitySnapshot{
		Overrides: map[string]bool{"copy": ok},
		States: map[string]model.CapabilityState{"copy": {
			State: state, Reason: copyRequirement, Requires: []string{"open_access_token", "developer_privilege", "single_file"},
		}},
	}
}

// 开放平台授权独立于网页会话。禁止重定向、自动重登和写入重试。
func openRequest(ctx context.Context, token, path string, payload map[string]int64, data any) error {
	client := netx.NewClient(30 * time.Second)
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	headers := map[string]string{"Platform": "open_platform", "Authorization": "Bearer " + token}
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		method = http.MethodPost
		headers["Content-Type"] = "application/json"
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	resp, err := client.Do(ctx, method, openBase+path, headers, body)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("123 云盘开放平台请求失败，请检查网络和开放平台令牌")
	}
	defer resp.Body.Close()
	var result struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || netx.DecodeJSON(resp, &result) != nil ||
		result.Code == nil || *result.Code != 0 || json.Unmarshal(result.Data, data) != nil {
		return errors.New("123 云盘开放平台未确认请求结果，请核实开放平台令牌和权限")
	}
	return nil
}

func verifyOpenAccount(ctx context.Context, token, uid string) (time.Time, error) {
	var info struct {
		UID       json.Number `json:"uid"`
		Developer struct {
			Start string `json:"startTime"`
			End   string `json:"endTime"`
		} `json:"developerInfo"`
	}
	id, err := strconv.ParseInt(uid, 10, 64)
	if err != nil || id <= 0 || token == "" {
		return time.Time{}, errors.New("无法确认 123 云盘账号 UID 或开放平台令牌")
	}
	if err := openRequest(ctx, token, "/user/info", nil, &info); err != nil {
		return time.Time{}, err
	}
	if info.UID.String() != uid {
		return time.Time{}, errors.New("123 云盘开放平台 UID 与登录账号不一致，请更换令牌或留空")
	}
	parse := func(value string) time.Time {
		if t, err := time.Parse(time.RFC3339, value); err == nil {
			return t
		}
		t, _ := time.ParseInLocation(time.DateTime, value, time.FixedZone("UTC+8", 8*3600))
		return t
	}
	now := time.Now()
	start, end := parse(info.Developer.Start), parse(info.Developer.End)
	if !now.Before(end) || (info.Developer.Start != "" && (start.IsZero() || now.Before(start))) {
		return time.Time{}, errors.New("未确认有效的 123 云盘开发者权益，请核实权益或留空令牌")
	}
	return end, nil
}

type openFile struct {
	ID      int64  `json:"fileID"`
	Name    string `json:"filename"`
	Type    *int   `json:"type"`
	Size    *int64 `json:"size"`
	Hash    string `json:"etag"`
	Status  *int   `json:"status"`
	Parent  *int64 `json:"parentFileID"`
	Trashed *int   `json:"trashed"`
}

func openDetail(ctx context.Context, token string, id int64, kind int) (*openFile, error) {
	var file openFile
	if err := openRequest(ctx, token, "/file/detail?fileID="+strconv.FormatInt(id, 10), nil, &file); err != nil {
		return nil, err
	}
	if file.ID != id || file.Type == nil || *file.Type != kind || file.Trashed == nil || *file.Trashed != 0 ||
		file.Status == nil || *file.Status > 100 || (kind == 0 && (file.Size == nil || *file.Size < 0)) {
		return nil, errors.New("无法确认 123 云盘文件或目录状态，请选择正常的单个文件和目标目录")
	}
	return &file, nil
}

func (d *Driver) Copy(ctx context.Context, c drive.Context, refs []drive.FileRef, parent, _ string) ([]string, error) {
	if len(refs) != 1 || (refs[0].IsDir != nil && *refs[0].IsDir) {
		return nil, drive.NotSupported(copyRequirement)
	}
	receipt, err := d.CopyWithReceipt(ctx, c, refs[0].ID, parent)
	if err != nil {
		return nil, err
	}
	return []string{receipt.TargetID}, nil
}

func (d *Driver) CopyWithReceipt(ctx context.Context, c drive.Context, sourceID, parent string) (*drive.CopyReceipt, error) {
	if !d.AccountCapabilities(c).Overrides["copy"] {
		return nil, drive.NotSupported(copyRequirement)
	}
	source, err := strconv.ParseInt(sourceID, 10, 64)
	if err != nil || source <= 0 || strconv.FormatInt(source, 10) != sourceID {
		return nil, errors.New("123 云盘复制需要有效的源文件 ID")
	}
	dest, err := strconv.ParseInt(toPan123FileID(parent), 10, 64)
	if err != nil || dest < 0 || dest == source || strings.TrimSpace(parent) == "" {
		return nil, errors.New("123 云盘复制需要有效的目标目录 ID")
	}
	token := c.Token.OpenAPIAccessToken
	if _, err := verifyOpenAccount(ctx, token, c.Token.ProviderAccountID); err != nil {
		return nil, err
	}
	before, err := openDetail(ctx, token, source, 0)
	if err != nil {
		return nil, err
	}
	if dest != 0 {
		if _, err := openDetail(ctx, token, dest, 1); err != nil {
			return nil, err
		}
	}
	var ids struct {
		Source int64 `json:"sourceFileId"`
		Target int64 `json:"targetFileId"`
	}
	// 开放平台参数表与请求示例采用不同的 ID 大小写。
	payload := map[string]int64{"fileId": source, "targetDirId": dest, "targetDirID": dest}
	uncertain := errors.New("123 云盘未能确认副本，请先核对目标目录，避免重复复制")
	if err := openRequest(ctx, token, "/file/copy", payload, &ids); err != nil ||
		ids.Source != source || ids.Target <= 0 || ids.Target == source || ids.Target == dest {
		return nil, uncertain
	}
	after, err := openDetail(ctx, token, ids.Target, 0)
	if err != nil || after.Parent == nil || *after.Parent != dest || *after.Size != *before.Size ||
		!strings.EqualFold(after.Hash, before.Hash) {
		return nil, uncertain
	}
	return &drive.CopyReceipt{SourceID: sourceID, TargetID: strconv.FormatInt(ids.Target, 10), Name: after.Name}, nil
}
