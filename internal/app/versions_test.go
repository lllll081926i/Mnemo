package app

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

func TestVersionDownloadIdentityAndLength(t *testing.T) {
	previous := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = previous; drive.SetTokenResolver(nil) })
	drive.SetTokenResolver(func(user, space string) (*model.TokenInfo, error) { return &model.TokenInfo{AccessToken: "test"}, nil })
	data := "old"
	rev := "old"
	netx.TestTransportHook = favoriteTestTransport(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		status := 200
		var body string
		switch req.URL.Path {
		case "/v1.0/me/drive/items/item/versions":
			body = `{"value":[{"id":"2.0","size":4,"lastModifiedDateTime":"2026-01-01T00:00:00Z"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/next"}`
		case "/v1.0/next":
			body = `{"value":[{"id":"1.0","size":3,"lastModifiedDateTime":"2025-01-01T00:00:00Z"}]}`
		case "/v1.0/me/drive/items/item/versions/1.0/content":
			status = 302
			h.Set("Location", "https://example.com/old")
		case "/old":
			if req.Header.Get("Authorization") != "" {
				t.Fatal("跨域下载不应携带账号授权")
			}
			body = data
		case "/2/files/list_revisions":
			args, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(args), `"mode":"id"`) {
				t.Fatal("缺少 ID 模式")
			}
			body = `{"entries":[{"id":"id:item","rev":"new","size":4,"server_modified":"2026-01-01T00:00:00Z"},{"id":"id:item","rev":"old","size":3,"server_modified":"2025-01-01T00:00:00Z"}]}`
		case "/2/files/download":
			if req.Header.Get("Dropbox-API-Arg") != `{"path":"rev:old"}` {
				t.Fatal("未按旧修订号下载")
			}
			h.Set("Dropbox-API-Result", `{"id":"id:item","rev":"`+rev+`"}`)
			body = data
		default:
			t.Fatalf("意外请求 %s", req.URL.Path)
		}
		return &http.Response{Request: req, StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, tc := range []struct{ provider, id, version string }{{"onedrive", "item", "1.0"}, {"dropbox", "id:item", "old"}} {
		user := model.BuildUserID(tc.provider, "qa")
		space := model.BuildDriveID(tc.provider, "qa")
		var buf bytes.Buffer
		save := func() error { return drive.WriteFileVersion(t.Context(), user, space, tc.id, tc.version, &buf) }
		data = "old"
		if err := save(); err != nil || buf.String() != "old" {
			t.Fatalf("%s %v %q", tc.provider, err, buf.String())
		}
		data = "x"
		if save() == nil {
			t.Fatal("短响应被当作成功")
		}
		data = "long"
		if save() == nil {
			t.Fatal("长响应被当作成功")
		}
		if tc.provider == "dropbox" {
			data = "old"
			rev = "new"
			if save() == nil {
				t.Fatal("修订号不符")
			}
		}
	}
}

func TestSaveVersionDoesNotReplaceOrLeavePartialFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	write := func(w io.Writer) error { _, err := io.WriteString(w, "original"); return err }
	if err := saveVersionToNewFile(path, func(io.Writer) error { return errors.New("传输中断") }); err == nil {
		t.Fatal("未报告中断")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := saveVersionToNewFile(path, write); err != nil {
		t.Fatal(err)
	}
	if err := saveVersionToNewFile(path, func(w io.Writer) error { _, err := io.WriteString(w, "replacement"); return err }); err == nil {
		t.Fatal("未拒绝覆盖")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatal(err)
	}
}
