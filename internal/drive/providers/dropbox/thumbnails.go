package dropbox

import (
	"context"
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"

	"mnemo-go/internal/drive"
)

func thumbnailSource(c drive.Context, item *Metadata) string {
	if item.Tag != "file" || item.Size <= 0 || item.Size > 20<<20 || !strings.HasPrefix(item.ID, "id:") {
		return ""
	}
	switch strings.ToLower(filepath.Ext(item.Name)) {
	case ".jpg", ".jpeg", ".png", ".tiff", ".tif", ".gif", ".webp", ".ppm", ".bmp":
		return drive.ThumbnailSource(c, item.ID, item.Rev)
	}
	return ""
}

func (d *Driver) Thumbnails(ctx context.Context, c drive.Context, revisions map[string]string) (map[string]string, error) {
	cl, err := clientOf(c)
	if err != nil {
		return nil, err
	}
	var entries []map[string]string
	for id, rev := range revisions {
		if strings.HasPrefix(id, "id:") && rev != "" {
			entries = append(entries, map[string]string{"path": id, "format": "jpeg", "size": "w128h128", "mode": "strict"})
		}
	}
	out := make(map[string]string)
	if len(entries) == 0 {
		return out, nil
	}
	var result struct {
		Entries []struct {
			Tag       string   `json:".tag"`
			Metadata  Metadata `json:"metadata"`
			Thumbnail string   `json:"thumbnail"`
		} `json:"entries"`
	}
	if err := cl.rpcAt(ctx, contentHost, "/files/get_thumbnail_batch", map[string]any{"entries": entries}, &result); err != nil {
		return nil, err
	}
	for _, entry := range result.Entries {
		meta := entry.Metadata
		if entry.Tag != "success" || meta.Rev == "" || revisions[meta.ID] != meta.Rev || len(entry.Thumbnail) > 256<<10 {
			continue
		}
		image, err := base64.StdEncoding.DecodeString(entry.Thumbnail)
		if err == nil && http.DetectContentType(image) == "image/jpeg" {
			out[meta.ID] = "data:image/jpeg;base64," + entry.Thumbnail
		}
	}
	return out, nil
}
