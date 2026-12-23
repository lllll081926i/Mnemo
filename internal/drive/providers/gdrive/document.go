package gdrive

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"mnemo-go/internal/drive"
)

var _ drive.ExportDriver = (*Driver)(nil)

func canCopy(f item) bool {
	return !f.Trashed && f.Shortcut == nil && f.MIME != "" && !strings.HasPrefix(f.MIME, "application/vnd.google-apps.") && f.Capabilities.CanCopy
}

func (d *Driver) Copy(ctx context.Context, c drive.Context, refs []drive.FileRef, parent, _ string) ([]string, error) {
	if len(refs) != 1 || !validID(refs[0].ID) || refs[0].ID == "root" {
		return nil, drive.NotSupported("Google Drive 仅支持复制单个普通文件")
	}
	receipt, err := d.CopyWithReceipt(ctx, c, refs[0].ID, parent)
	if err != nil {
		return nil, err
	}
	return []string{receipt.TargetID}, nil
}

func (*Driver) CopyWithReceipt(ctx context.Context, c drive.Context, sourceID, parent string) (*drive.CopyReceipt, error) {
	if !validID(sourceID) || sourceID == "root" {
		return nil, drive.NotSupported("请选择普通文件")
	}
	cl, err := newClient(c)
	if err != nil {
		return nil, err
	}
	source, err := cl.detail(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if !canCopy(*source) {
		return nil, errors.New("该文件不允许复制，或不是普通文件")
	}
	dst, err := cl.detail(ctx, root(c, parent))
	if err != nil {
		return nil, err
	}
	if dst.MIME != folderMIME || dst.Trashed || !dst.Capabilities.CanAddChildren {
		return nil, errors.New("目标必须是允许写入的文件夹")
	}
	var result item
	err = cl.json(ctx, http.MethodPost, "/files/"+source.ID+"/copy", url.Values{"fields": {"id,name,parents,trashed"}}, map[string]any{
		"name": source.Name, "parents": []string{dst.ID},
	}, &result)
	if err != nil {
		return nil, err
	}
	if !validID(result.ID) || result.ID == source.ID || result.ID == dst.ID || result.ID == "root" || result.Trashed || len(result.Parents) != 1 || result.Parents[0] != dst.ID {
		return nil, errors.New("Google Drive 未确认副本 ID 与目标目录，请先核对目标")
	}
	return &drive.CopyReceipt{SourceID: sourceID, TargetID: result.ID, Name: result.Name}, nil
}

var exportTypes = map[string]string{
	"pdf":  "application/pdf",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

func exportFormats(f item) []string {
	if f.Trashed || f.Shortcut != nil || f.Capabilities.CanDownload == nil || !*f.Capabilities.CanDownload {
		return nil
	}
	switch f.MIME {
	case "application/vnd.google-apps.document":
		return []string{"docx", "pdf"}
	case "application/vnd.google-apps.spreadsheet":
		return []string{"xlsx", "pdf"}
	case "application/vnd.google-apps.presentation":
		return []string{"pptx", "pdf"}
	}
	return nil
}

func (*Driver) ExportFile(ctx context.Context, c drive.Context, id, format string) ([]byte, error) {
	cl, err := newClient(c)
	if err != nil {
		return nil, err
	}
	f, err := cl.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(exportFormats(*f), format) {
		return nil, errors.New("当前文档不支持此导出格式或没有下载权限")
	}
	media := exportTypes[format]
	target := apiHost + apiPath + "/files/" + f.ID + "/export?mimeType=" + url.QueryEscape(media)
	status, headers, data, err := cl.exchangeLimited(ctx, http.MethodGet, target, nil, nil, false, 10<<20)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, statusError(status, data)
	}
	contentType, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	if contentType != media && contentType != "application/octet-stream" {
		return nil, errors.New("Google Drive 返回的导出类型与请求不符")
	}
	signature := []byte("PK\x03\x04")
	if format == "pdf" {
		signature = []byte("%PDF-")
	}
	if !bytes.HasPrefix(data, signature) {
		return nil, errors.New("Google Drive 未返回可识别的文档")
	}
	return data, nil
}
