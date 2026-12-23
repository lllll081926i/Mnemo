package aliopen

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

func TestVideoSources(t *testing.T) {
	previous, limiter := netx.TestTransportHook, aliOpenLimiter
	aliOpenLimiter = newAliOpenRateLimiter(2, 0)
	t.Cleanup(func() { netx.TestTransportHook = previous; aliOpenLimiter = limiter })
	const streams = `{"file_id":"movie","video_preview_play_info":{"live_transcoding_task_list":[{"template_id":"HD","status":"finished","url":"https://media.example/hd.m3u8"},{"template_id":"LD","status":"running","url":"https://media.example/ld"},{"template_id":"FHD","status":"finished","url":"https://media.example/fhd?expires=1100000000"},{"template_id":"HD","status":"finished","url":"https://media.example/hd2"}]}}`
	const origin = `{"url":"https://media.example/original","size":180}`
	for _, tc := range []struct {
		origin, stream string
		count          int
		noOrigin       bool
	}{
		{origin, streams, 2, false}, {origin, `{"file_id":"other"}`, 1, false}, {origin, `{"code":"Forbidden"}`, 1, false}, {"{}", streams, 1, true}, {"{}", "{}", 0, true},
	} {
		netx.TestTransportHook = aliOpenRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			body := tc.origin
			switch req.URL.Path {
			case "/adrive/v1.0/openFile/getVideoPreviewPlayInfo":
				var data map[string]any
				if err := json.NewDecoder(req.Body).Decode(&data); err != nil || data["drive_id"] != "resource" || data["file_id"] != "movie" || data["category"] != "live_transcoding" {
					t.Errorf("错误的转码请求 %v", data)
				}
				body = tc.stream
			case "/adrive/v1.0/openFile/getDownloadUrl":
			default:
				return nil, fmt.Errorf("未知请求 %s", req.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: req}, nil
		})
		c := drive.Context{DriveID: "drive", Token: &model.TokenInfo{RefreshToken: mustJSON(Session{AccessToken: "test", DriveID: "drive", ResourceDriveID: "resource"})}}
		got, err := (&Driver{}).GetVideoPreview(t.Context(), c, "r:movie")
		if tc.count == 0 {
			if err == nil {
				t.Fatal("无可用播放源未报错")
			}
			continue
		}
		if err != nil || len(got.Qualities) != tc.count || got.NoOrigin != tc.noOrigin {
			t.Fatalf("画质错误 %v %v", got, err)
		}
		if tc.stream == streams {
			q := got.Qualities[tc.count-1]
			if q.Type != "hls" || q.Value != "hd" || q.URL != "https://media.example/hd.m3u8" {
				t.Fatal(q)
			}
		}
	}
}
