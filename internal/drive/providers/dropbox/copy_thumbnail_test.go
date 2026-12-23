package dropbox

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func TestCopyRequiresConfirmedTarget(t *testing.T) {
	c := drive.Context{UserID: "dbx-test", DriveID: "dbx-drive", Token: &model.TokenInfo{AccessToken: "test"}}
	for _, sample := range []struct {
		body string
		ok   bool
	}{
		{`{}`, false},
		{`{"metadata":{".tag":"file","name":"a.jpg","path_display":"/dest/a.jpg"}}`, false},
		{`{"metadata":{".tag":"file","name":"a.jpg","id":"id:source","path_display":"/dest/a.jpg"}}`, false},
		{`{"metadata":{".tag":"file","name":"a.jpg","id":"id:other","path_display":"/wrong/a.jpg"}}`, false},
		{`{"metadata":{".tag":"file","name":"a (1).jpg","id":"id:target","path_display":"/dest/a (1).jpg"}}`, true},
	} {
		t.Run(sample.body, func(t *testing.T) {
			withDropboxTransport(t, dropboxRoundTripper(func(req *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				if body["path"] == "id:source" {
					return dropboxResponse(req, 200, `{"id":"id:source","name":"a.jpg"}`), nil
				}
				if body["path"] == "id:dest" {
					return dropboxResponse(req, 200, `{".tag":"folder","id":"id:dest","path_display":"/dest"}`), nil
				}
				if body["to_path"] != "/dest/a.jpg" || body["autorename"] != true {
					t.Fatalf("错误目标：%+v", body)
				}
				return dropboxResponse(req, 200, sample.body), nil
			}))
			ids, err := (&Driver{}).Copy(t.Context(), c, []drive.FileRef{{ID: "id:source"}}, "id:dest", "")
			if !sample.ok {
				if err == nil || len(ids) != 0 {
					t.Fatal("未确认目标就返回成功")
				}
				return
			}
			target, ok := drive.CachedFile(c.UserID, c.DriveID, "id:target")
			if err != nil || len(ids) != 1 || ids[0] != "id:source" || !ok || target.Name != "a (1).jpg" {
				t.Fatalf("复制结果错误：%+v %v %+v", ids, err, target)
			}
		})
	}
}

func TestThumbnailBatchChecksIdentityAndRevision(t *testing.T) {
	c := drive.Context{UserID: "u", DriveID: "d", Token: &model.TokenInfo{AccessToken: "never-expose"}}
	file := mapItem(&Metadata{Tag: "file", ID: "id:1", Rev: "v1", Name: "a.JPG", Size: 17}, c, RootID)
	if !strings.HasPrefix(file.Thumbnail, "mnemo-thumbnail:") || strings.Contains(file.Thumbnail, "never-expose") {
		t.Fatalf("缩略图标识错误")
	}
	if thumbnailSource(c, &Metadata{Tag: "file", ID: "id:1", Rev: "v1", Name: "a.jpg", Size: 21 << 20}) != "" {
		t.Fatal("大文件不应请求缩略图")
	}
	withDropboxTransport(t, dropboxRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != contentHost+"/files/get_thumbnail_batch" {
			t.Fatalf("错误地址：%s", req.URL)
		}
		return dropboxResponse(req, 200, `{"entries":[{".tag":"failure"},{".tag":"success","metadata":{"id":"id:1","rev":"v1"},"thumbnail":"/9j/AA=="},{".tag":"success","metadata":{"id":"id:2","rev":"old"},"thumbnail":"/9j/AA=="}]}`), nil
	}))
	got, err := (&Driver{}).Thumbnails(t.Context(), c, map[string]string{"id:1": "v1", "id:2": "v2"})
	if err != nil || len(got) != 1 || got["id:1"] != "data:image/jpeg;base64,/9j/AA==" {
		t.Fatalf("错误缩略图：%+v %v", got, err)
	}
}
