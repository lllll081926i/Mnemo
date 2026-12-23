package guangya

import (
	"encoding/json"
	"fmt"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"net/http"
	"testing"
)

func TestImportRequiresExplicitSaveAndChecksTask(t *testing.T) {
	previous := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = previous })
	writes, queries := 0, 0
	netx.TestTransportHook = guangyaRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		switch req.URL.Path {
		case "/userres/v1/get_share_access_token":
			if body["shareId"] != "example" || body["code"] != "1234" {
				t.Errorf("分享参数错误 %v", body)
			}
			return guangyaResponse(req, 200, `{"code":0,"data":{"accessToken":"stub"}}`), nil
		case "/userres/v1/get_share_page_files_list":
			if body["cursor"] == nil {
				return guangyaResponse(req, 200, `{"code":0,"data":{"cursor":23,"list":[{"fileId":"a","fileName":"目录","resType":2}]}}`), nil
			}
			if body["cursor"] != float64(23) {
				t.Fatalf("游标错误 %v", body)
			}
			return guangyaResponse(req, 200, `{"code":0,"data":{"list":[{"fileId":"b","fileName":"说明.txt","fileSize":19}]}}`), nil
		case "/userres/v1/restore_share":
			writes++
			if body["parentId"] != "target" || body["accessToken"] != "stub" {
				t.Errorf("目标错误 %v", body)
			}
			if writes > 1 {
				return guangyaResponse(req, 200, `{"code":0,"data":{}}`), nil
			}
			return guangyaResponse(req, 200, `{"code":0,"data":{"taskId":"task"}}`), nil
		case "/userres/v1/get_task_status":
			queries++
			if body["taskId"] != "task" {
				t.Errorf("任务错误 %v", body)
			}
			return guangyaResponse(req, 200, `{"code":0,"data":{"status":2}}`), nil
		}
		return nil, fmt.Errorf("意外路径 %s", req.URL.Path)
	})
	d := &Driver{}
	c := drive.Context{Token: &model.TokenInfo{AccessToken: "test", RefreshToken: mustJSON(&Session{AccessToken: "test", DeviceID: "device"})}}
	s, err := d.ImportShareSession(t.Context(), c, "https://www.guangyapan.com/s/example?code=1234", "")
	if err != nil || len(s.Files) != 2 || !s.Files[0].IsDir || s.Files[1].Size != 19 || writes != 0 {
		t.Fatalf("只读预览失败 %v %v", s, err)
	}
	items, err := d.SaveShareReceipt(t.Context(), c, s, []string{"a", "b"}, "target")
	if err != nil || len(items) != 2 || items[0].Status != "submitted" || items[1].TaskID != "task" {
		t.Fatalf("提交回执错误 %v %v", items, err)
	}
	checked, err := d.VerifyShareReceipt(t.Context(), c, items)
	if err != nil || checked[0].Status != "unknown" || checked[1].Status != "unknown" || queries != 1 || writes != 1 {
		t.Fatalf("批次核验错误 %v %v", checked, err)
	}
	if _, err = d.SaveShareReceipt(t.Context(), c, s, []string{"a"}, "target"); err == nil {
		t.Fatal("缺少任务 ID 仍认定成功")
	}
}
