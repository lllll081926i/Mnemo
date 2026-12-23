package app

import (
	"io"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"net/http"
	"strings"
	"testing"
)

func TestIncrementalChecksUseReadOnlyCursors(t *testing.T) {
	previous := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = previous; drive.SetTokenResolver(nil) })
	drive.SetTokenResolver(func(string, string) (*model.TokenInfo, error) { return &model.TokenInfo{AccessToken: "test"}, nil })
	netx.TestTransportHook = favoriteTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/v1.0/me/drive/root/delta":
			if req.URL.Query().Get("token") != "latest" {
				t.Fatal("首轮未使用最新游标")
			}
			body = `{"value":[],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/first"}`
		case "/v1.0/first":
			body = `{"value":[{"deleted":{}}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/more"}`
		case "/v1.0/more":
			body = `{"value":[],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/last"}`
		case "/2/files/list_folder/get_latest_cursor":
			body = `{"cursor":"first"}`
		case "/2/files/list_folder/continue":
			args, _ := io.ReadAll(req.Body)
			if strings.TrimSpace(string(args)) != `{"cursor":"first"}` {
				t.Fatal("增量请求缺少原游标")
			}
			body = `{"entries":[{".tag":"deleted"}],"cursor":"last","has_more":false}`
		default:
			t.Fatalf("意外请求 %s", req.URL.Path)
		}
		return &http.Response{Request: req, StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, p := range []string{"onedrive", "dropbox"} {
		user := model.BuildUserID(p, "qa")
		space := model.BuildDriveID(p, "qa")
		cursor, changed, err := drive.CheckChanges(t.Context(), user, space, "")
		if err != nil || changed || !strings.HasSuffix(cursor, "first") {
			t.Fatal(cursor, changed, err)
		}
		next, changed, err := drive.CheckChanges(t.Context(), user, space, cursor)
		if err != nil || !changed || !strings.HasSuffix(next, "last") {
			t.Fatal(next, changed, err)
		}
	}
}
