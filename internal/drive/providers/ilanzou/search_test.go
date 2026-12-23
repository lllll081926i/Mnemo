package ilanzou

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func serveILanzou(t *testing.T, handler http.HandlerFunc) drive.Context {
	t.Helper()
	withNoThrottle(t)
	old := ILANZOU_CONF.Base
	srv := httptest.NewServer(handler)
	ILANZOU_CONF.Base = srv.URL
	t.Cleanup(func() { srv.Close(); ILANZOU_CONF.Base = old })
	return drive.Context{DriveID: "drive", Token: &model.TokenInfo{AccessToken: "test"}}
}

func TestSearchOnline(t *testing.T) {
	c := serveILanzou(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/proved/record/search/list" || q.Get("folderId") != "0" {
			t.Errorf("请求参数错误 %v", q)
		}
		if q.Get("search") != "文档" {
			fmt.Fprint(w, `{"code":200,"list":[{}]}`)
			return
		}
		if q.Get("offset") == "1" {
			fmt.Fprint(w, `{"code":200,"list":[{"fileType":1,"fileId":"123","folderId":47,"fileName":"文档一"}],"totalPage":2}`)
			return
		}
		fmt.Fprint(w, `{"code":200,"data":{"list":[{"fileType":2,"folderId":"56","parentId":91,"folderName":"文档夹"}],"totalPage":2}}`)
	})
	d := &Driver{}
	rows, err := d.Search(context.Background(), c, "文档")
	if err != nil || len(rows) != 2 || rows[0].ParentFileID != "47" || rows[1].ParentFileID != "91" || !rows[1].IsDir || !d.Capabilities().Search {
		t.Fatalf("结果错误 %v %v", rows, err)
	}
	if _, err = d.Search(context.Background(), c, "无效"); err == nil {
		t.Fatal("无效文件未报错")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = d.Search(ctx, c, "文档"); !errors.Is(err, context.Canceled) {
		t.Fatal("取消无效")
	}
}
