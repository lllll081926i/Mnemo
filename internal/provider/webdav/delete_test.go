package webdav

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mnemo-go/internal/model"
)

func TestDeleteCollectionDoesNotFallBackToDeletingChildren(t *testing.T) {
	for _, test := range []struct {
		name, path, want string
		status           int
		body, reason     string
	}{
		{"目录补斜杠", "/目录 #1", "/dav/目录 #1/", 204, "", ""},
		{"目录原有斜杠", "/项目/", "/dav/项目/", 204, "", ""},
		{"普通文件", "/文件.txt", "/dav/文件.txt", 204, "", ""},
		{"拒绝", "/项目/", "/dav/项目/", 403, "", "拒绝删除整个文件夹"},
		{"锁定", "/项目/", "/dav/项目/", 423, "", "423"},
		{"部分失败", "/项目/", "/dav/项目/", 207, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/项目/a</d:href><d:status>HTTP/1.1 423 Locked</d:status></d:response></d:multistatus>`, "部分项目"},
		{"空回执", "/项目/", "/dav/项目/", 207, "", "未确认"},
		{"登录页", "/项目/", "/dav/项目/", 200, "<html></html>", "未确认"},
		{"异步受理", "/项目/", "/dav/项目/", 202, "", "未确认"},
		{"重定向", "/项目/", "/dav/项目/", 301, "", "重定向目标"},
		{"挂载根", "/", "", 0, "", "挂载根"},
		{"路径别名", "/dav/", "", 0, "", "挂载根"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "PROPFIND" {
					if r.Header.Get("Depth") != "0" {
						t.Error("不应枚举子项")
					}
					kind := "<D:collection/>"
					if strings.HasSuffix(r.URL.Path, ".txt") {
						kind = ""
					}
					w.WriteHeader(207)
					fmt.Fprintf(w, `<D:multistatus xmlns:D="DAV:"><D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype>%s</D:resourcetype></D:prop></D:propstat></D:response></D:multistatus>`, r.URL.EscapedPath(), kind)
					return
				}
				calls++
				if r.Method != "DELETE" || r.URL.Path != test.want || calls > 1 {
					t.Errorf("意外写请求 %s %q", r.Method, r.URL.Path)
					w.WriteHeader(500)
					return
				}
				if test.status == 301 {
					w.Header().Set("Location", "/dav/")
				}
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer srv.Close()
			client, err := New(&model.ConnConfig{Endpoint: srv.URL + "/dav/"}, 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			err = client.Delete(t.Context(), test.path)
			if test.reason == "" && err != nil || test.reason != "" && (err == nil || !strings.Contains(err.Error(), test.reason)) {
				t.Fatal(err)
			}
			if test.want == "" && calls != 0 || test.want != "" && calls != 1 {
				t.Fatalf("删除次数 %d", calls)
			}
		})
	}
}

func TestJianguoyunFolderPermissionMessages(t *testing.T) {
	client, err := New(&model.ConnConfig{Endpoint: "https://dav.jianguoyun.com/dav/"}, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{
		{"/同步/", 403, "坚果云拒绝删除顶层同步文件夹"},
		{"/同步/子目录/", 403, "服务器拒绝删除整个文件夹"},
		{"/同步/", 423, "DELETE 423"},
	} {
		calls := 0
		client.HTTP.Transport = testUploadTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "DELETE" || req.URL.Path != "/dav"+tc.path || calls > 1 {
				t.Fatalf("意外请求 %s %s", req.Method, req.URL.Path)
			}
			return &http.Response{StatusCode: tc.status, Header: make(http.Header), Request: req, Body: http.NoBody}, nil
		})
		err := client.Delete(t.Context(), tc.path)
		if err == nil || !strings.Contains(err.Error(), tc.want) || calls != 1 {
			t.Fatalf("目录 %s 提示错误 %v", tc.path, err)
		}
	}
}
