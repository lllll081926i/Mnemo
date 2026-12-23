package aliopen

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

type previewResponse struct {
	FileID  string `json:"file_id"`
	DriveID string `json:"drive_id"`
	Preview struct {
		Tasks []struct {
			ID     string `json:"template_id"`
			Label  string `json:"template_name"`
			Status string `json:"status"`
			URL    string `json:"url"`
			Width  int    `json:"template_width"`
			Height int    `json:"template_height"`
		} `json:"live_transcoding_task_list"`
	} `json:"video_preview_play_info"`
}

func (cl *client) transcodes(ctx context.Context, ref FileRef) ([]model.VideoQuality, error) {
	driveID := cl.scopedDriveID(ref.Scope)
	var response previewResponse
	err := cl.apiPost(ctx, "/adrive/v1.0/openFile/getVideoPreviewPlayInfo", map[string]any{
		"file_id": ref.FID, "drive_id": driveID, "category": "live_transcoding", "url_expire_sec": defaultDownloadExpireSec,
	}, &response)
	if err != nil {
		return nil, err
	}
	if response.FileID != "" && response.FileID != ref.FID || response.DriveID != "" && response.DriveID != driveID {
		return nil, errors.New("阿里云盘返回的视频标识与请求不符")
	}
	var choices []model.VideoQuality
	seen := map[string]bool{"origin": true}
	for _, task := range response.Preview.Tasks {
		id := strings.ToLower(strings.TrimSpace(task.ID))
		if id == "" || seen[id] || !strings.EqualFold(task.Status, "finished") {
			continue
		}
		link, err := url.Parse(task.URL)
		if err != nil || link.Scheme != "https" || link.Hostname() == "" {
			continue
		}
		expires := driveutil.GetExpiresTime(task.URL)
		if expires > 0 && expires <= time.Now().UnixMilli() {
			continue
		}
		label := strings.TrimSpace(task.Label)
		if label == "" {
			label = task.ID
		}
		choices = append(choices, model.VideoQuality{Quality: id, Value: id, Label: label, Height: task.Height, Width: task.Width, Type: "hls", URL: task.URL, ExpireTime: expires, ForceProxy: true})
		seen[id] = true
	}
	return choices, nil
}

func (*Driver) GetVideoPreview(ctx context.Context, c drive.Context, fileID string) (*model.VideoPreview, error) {
	cl, err := clientOfContext(ctx, c)
	if err != nil {
		return nil, err
	}
	ref := parseRef(fileID)
	origin, size, headers, expires, originalErr := cl.DownloadInfo(ctx, ref.Scope, ref.FID, 0)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if errors.Is(originalErr, drive.ErrUnauthorized) {
		return nil, originalErr
	}
	// 原画与转码地址可能使用不同的请求头，分别绑定到对应画质。
	preview := &model.VideoPreview{DriveID: c.DriveID, FileID: fileID, Size: size}
	if originalErr == nil && (expires <= 0 || expires > time.Now().UnixMilli()) {
		preview.Qualities = append(preview.Qualities, model.VideoQuality{Quality: "origin", Label: "原画", Value: "origin", URL: origin, Headers: headers, ExpireTime: expires, ForceProxy: true})
	} else {
		preview.NoOrigin = true
	}
	extraCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	options, transcodeErr := cl.transcodes(extraCtx, ref)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	preview.Qualities = append(preview.Qualities, options...)
	if len(preview.Qualities) == 0 {
		return nil, errors.Join(errors.New("阿里云盘没有可用的原画或转码地址"), originalErr, transcodeErr)
	}
	return preview, nil
}
