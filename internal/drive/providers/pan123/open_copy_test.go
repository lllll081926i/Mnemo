package pan123

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

const developerReply = `{"code":0,"data":{"uid":9007199254740993,"developerInfo":{"startTime":"2024-01-01 00:00:00","endTime":"2099-01-01 00:00:00"}}}`

func TestOpenCopyLogin(t *testing.T) {
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old })
	calls := 0
	netx.TestTransportHook = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host + req.URL.Path {
		case "login.123pan.com/api/user/sign_in":
			var payload map[string]any
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || payload["open_access_token"] != nil {
				t.Fatal("网页登录意外携带开放平台令牌")
			}
			return pan123JSONResponse(`{"code":200,"data":{"token":"web-test"}}`, req), nil
		case "yun.123pan.com/b/api/user/info":
			if req.Header.Get("Authorization") != "Bearer web-test" {
				t.Fatal("未使用网页授权")
			}
			return pan123JSONResponse(`{"code":0,"data":{"Uid":9007199254740993}}`, req), nil
		case "open-api.123pan.com/api/v1/user/info":
			if req.Header.Get("Authorization") != "Bearer open-test" {
				t.Fatal("未使用独立开放平台授权")
			}
			calls++
			return pan123JSONResponse(developerReply, req), nil
		}
		t.Fatalf("意外请求 %v", req.URL)
		return nil, nil
	})
	d := &Driver{}
	for _, open := range []string{"", "open-test"} {
		tok, err := authLogin(context.Background(), drive.AuthRequest{Config: map[string]string{"username": "123456", "password": "pwd", "open_access_token": open}})
		if err != nil {
			t.Fatal(err)
		}
		if tok.ProviderAccountID != "9007199254740993" || tok.OpenAPIAccessToken != open || d.AccountCapabilities(drive.Context{Token: tok}).Overrides["copy"] != (open != "") {
			t.Fatal("开放平台授权与登录账号不匹配")
		}
		if _, _, ok := storedPan123Credentials(tok); !ok {
			t.Fatal("丢失网页凭据")
		}
	}
	if calls != 1 {
		t.Fatal("未填令牌时不应请求开放平台")
	}
}

func TestOpenCopyProof(t *testing.T) {
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old })
	const source = `{"code":0,"data":{"fileID":11,"filename":"a","type":0,"size":5,"etag":"abc","status":0,"parentFileID":1,"trashed":0}}`
	const target = `{"code":0,"data":{"fileID":22,"filename":"b","type":0,"size":5,"etag":"abc","status":0,"parentFileID":10,"trashed":0}}`
	const copied = `{"code":0,"data":{"sourceFileId":11,"targetFileId":22}}`
	for _, tc := range []struct {
		name, info, src, receipt, dst string
		writes                        int
		success                       bool
	}{
		{"成功", developerReply, source, copied, target, 1, true},
		{"账号不一致", strings.Replace(developerReply, "9007199254740993", "1", 1), source, copied, target, 0, false},
		{"已过期", strings.Replace(developerReply, "2099", "2025", 1), source, copied, target, 0, false},
		{"缺少业务码", strings.Replace(developerReply, `"code":0,`, "", 1), source, copied, target, 0, false},
		{"目录", developerReply, strings.Replace(source, `"type":0`, `"type":1`, 1), copied, target, 0, false},
		{"目标缺失", developerReply, source, `{"code":0,"data":{"sourceFileId":11}}`, target, 1, false},
		{"来源不一致", developerReply, source, strings.Replace(copied, "11", "19", 1), target, 1, false},
		{"目标为源", developerReply, source, strings.Replace(copied, "22", "11", 1), target, 1, false},
		{"目录不一致", developerReply, source, copied, strings.Replace(target, "10", "12", 1), 1, false},
		{"缺少大小", developerReply, source, copied, strings.Replace(target, `"size":5,`, "", 1), 1, false},
		{"内容不一致", developerReply, source, copied, strings.Replace(target, "abc", "def", 1), 1, false},
		{"读回失败", developerReply, source, copied, `{"code":404}`, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			netx.TestTransportHook = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Scheme != "https" || req.URL.Host != "open-api.123pan.com" || req.Header.Get("Authorization") != "Bearer open-test" || req.Header.Get("Platform") != "open_platform" {
					t.Fatal("开放平台授权错误")
				}
				switch req.Method + " " + req.URL.RequestURI() {
				case "GET /api/v1/user/info":
					return pan123JSONResponse(tc.info, req), nil
				case "GET /api/v1/file/detail?fileID=11":
					return pan123JSONResponse(tc.src, req), nil
				case "GET /api/v1/file/detail?fileID=10":
					return pan123JSONResponse(`{"code":0,"data":{"fileID":10,"type":1,"status":0,"trashed":0}}`, req), nil
				case "GET /api/v1/file/detail?fileID=22":
					return pan123JSONResponse(tc.dst, req), nil
				case "POST /api/v1/file/copy":
					writes++
					var payload map[string]int64
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || payload["fileId"] != 11 || payload["targetDirID"] != 10 || payload["targetDirId"] != 10 {
						t.Fatal("复制参数错误")
					}
					return pan123JSONResponse(tc.receipt, req), nil
				}
				t.Fatalf("意外请求 %v", req.URL)
				return nil, nil
			})
			account := drive.Context{Token: &model.TokenInfo{ProviderAccountID: "9007199254740993", OpenAPIAccessToken: "open-test", RefreshToken: `{"developer_end":"2099-01-01T00:00:00Z"}`}}
			got, err := (&Driver{}).CopyWithReceipt(context.Background(), account, "11", "10")
			if (err == nil) != tc.success || writes != tc.writes || (got != nil) != tc.success {
				t.Fatalf("写入 %d 次，回执 %+v，错误 %v", writes, got, err)
			}
			if tc.success && (got.SourceID != "11" || got.TargetID != "22" || got.Name != "b") {
				t.Fatalf("副本回执错误 %+v", got)
			}
		})
	}
}

func TestOpenCopyRejectsWithoutAuthorization(t *testing.T) {
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old })
	netx.TestTransportHook = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("未授权时不应请求开放平台")
		return nil, nil
	})
	d := &Driver{}
	for _, token := range []*model.TokenInfo{nil, {AccessToken: "web-test"}, {ProviderAccountID: "123", OpenAPIAccessToken: "open-test", RefreshToken: `{"developer_end":"2020-01-01T00:00:00Z"}`}} {
		c := drive.Context{Token: token}
		if d.AccountCapabilities(c).Overrides["copy"] {
			t.Fatal("未授权时不得开启复制")
		}
		if ids, err := d.Copy(context.Background(), c, []drive.FileRef{{ID: "11"}}, RootID, ""); err == nil || len(ids) > 0 {
			t.Fatal("未授权时不得复制")
		}
	}
}
