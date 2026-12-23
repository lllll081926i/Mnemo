package pikpak

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

func TestSearchPrefixPaging(t *testing.T) {
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old })
	duplicate := false
	netx.TestTransportHook = pikpakRoundTripper(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.URL.Path != "/drive/v1/files" || !strings.Contains(q.Get("filters"), `"prefix":"中文"`) || q.Has("parent_id") {
			t.Errorf("搜索参数错误 %v", q)
		}
		if q.Get("page_token") == "" || duplicate {
			return pikpakResponse(req, 200, `{"files":[{"id":"1","name":"中文一","parent_id":"dir","size":"142"}],"next_page_token":"p2"}`), nil
		}
		return pikpakResponse(req, 200, `{"files":[{"id":"2","name":"中文二","kind":"drive#folder"},{"id":"3","name":"中文三","trashed":true}]}`), nil
	})
	d := &Driver{}
	c := drive.Context{DriveID: "drive", Token: &model.TokenInfo{AccessToken: "test"}}
	files, err := d.Search(context.Background(), c, "中文")
	if err != nil || len(files) != 2 || files[0].ParentFileID != "dir" || files[0].Size != 142 || !files[1].IsDir || !d.Capabilities().Search {
		t.Fatalf("搜索失败 %v %v", files, err)
	}
	duplicate = true
	if _, err = d.Search(context.Background(), c, "中文"); err == nil {
		t.Fatal("重复标记未报错")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = d.Search(ctx, c, "中文"); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消未生效 %v", err)
	}
}
