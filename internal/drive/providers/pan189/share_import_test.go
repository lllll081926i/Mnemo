package pan189

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

func TestImportShareToPersonalCloud(t *testing.T) {
	old, limiter := netx.TestTransportHook, pan189Limiter
	pan189Limiter = newRateLimiter(2, 0)
	t.Cleanup(func() { netx.TestTransportHook = old; pan189Limiter = limiter })
	submitted := 0
	netx.TestTransportHook = pan189AuthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/api/open/share/getShareInfoByCodeV2.action":
			body = `{"fileId":912345678901234567,"isFolder":true,"shareMode":1}`
		case "/api/open/share/checkAccessCode.action":
			if req.URL.Query().Get("accessCode") != "abcd" {
				t.Fatal("未使用访问码")
			}
			body = `{"shareId":123456789012345678}`
		case "/api/open/share/listShareDir.action":
			if req.URL.Query().Get("fileId") != "912345678901234567" {
				t.Fatal("分享文件 ID 精度丢失")
			}
			body = `{"fileListAO":{"fileList":[{"id":3,"name":"材料","size":15}],"folderList":[{"id":"9","name":"文件夹"}]}}`
		case "/api/open/batch/createBatchTask.action":
			submitted++
			if req.FormValue("shareId") != "123456789012345678" || req.FormValue("targetFolderId") != "44" || req.FormValue("type") != "SHARE_SAVE" || !strings.Contains(req.FormValue("taskInfos"), `"isFolder":1`) {
				t.Fatalf("转存参数不符 %v", req.PostForm)
			}
			body = `{"taskId":"123"}`
		case "/api/open/batch/checkBatchTask.action":
			body = `{"taskStatus":4,"taskId":"123"}`
		default:
			return nil, fmt.Errorf("意外请求 %s", req.URL.Path)
		}
		return pan189AuthResponse(req, 200, nil, body), nil
	})
	c := drive.Context{Token: &model.TokenInfo{AccessToken: "key", RefreshToken: mustJSON(Session{SessionKey: "key", SessionSecret: "secret", CloudType: CloudPersonal})}}
	d := &Driver{}
	s, err := d.ImportShareSession(t.Context(), c, "https://cloud.189.cn/t/example", "abcd")
	if err != nil || len(s.Files) != 2 || !s.Files[0].IsDir || submitted != 0 {
		t.Fatalf("预览错误 %v %v", s, err)
	}
	if _, err = d.SaveShareReceipt(t.Context(), c, s, []string{"9"}, PAN189FamilyRoot); err == nil || submitted != 0 {
		t.Fatal("错误地向家庭云提交")
	}
	items, err := d.SaveShareReceipt(t.Context(), c, s, []string{"9", "3"}, "pan189:personal:44")
	if err != nil || items[0].TaskID != "123" || items[1].Status != "submitted" {
		t.Fatalf("提交失败 %v %v", items, err)
	}
	checked, err := d.VerifyShareReceipt(t.Context(), c, items)
	if err != nil || checked[0].Status != "unknown" || submitted != 1 {
		t.Fatalf("回执错误 %v %v", checked, err)
	}
}
