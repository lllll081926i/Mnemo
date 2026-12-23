package pan139

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

func TestGroupReadOnly(t *testing.T) {
	c := testPan139FamilyContext()
	group, err := parseGroupConfig(map[string]string{"group_id": "group-9", "group_root": "folder-7"})
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err = json.Unmarshal([]byte(c.Token.RefreshToken), &saved); err != nil {
		t.Fatal(err)
	}
	saved["group"] = group
	c.Token.RefreshToken = mustJSON(saved)
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old })
	calls := 0
	netx.TestTransportHook = pan139RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		if body["groupID"] != "group-9" || body["cloudID"] != "group-9" || req.Header.Get("X-Yun-Svc-Type") != "1" {
			t.Fatalf("群参数错误 %v", body)
		}
		switch req.URL.Path {
		case "/orchestration/group-rebuild/content/v1.0/queryGroupContentList":
			if body["catalogID"] != "folder-7" || body["path"] != "folder-7" {
				t.Fatalf("目录错误 %v", body)
			}
			return pan139Response(req, 200, nil, `{"success":true,"data":{"getGroupContentResult":{"parentCatalogID":"folder-7","nodeCount":2,"catalogList":[{"catalogID":"sub","catalogName":"资料"}],"contentList":[{"contentID":"a","contentName":"文件.txt","contentSize":72}]}}}`), nil
		case "/orchestration/group-rebuild/groupManage/v1.0/getGroupFileDownLoadURL":
			if body["contentID"] != "a" || body["path"] != "folder-7" {
				t.Fatal("未使用群文件的原始位置")
			}
			return pan139Response(req, 200, nil, `{"success":true,"data":{"downloadURL":"https://example.org/a"}}`), nil
		default:
			return nil, fmt.Errorf("意外请求 %s", req.URL.Path)
		}
	})
	d := &Driver{}
	ctx := t.Context()
	roots, _, err := d.ListPage(ctx, c, RootID, "")
	if err != nil || len(roots) != 3 || !roots[2].CopyBlocked {
		t.Fatalf("缺少共享群入口 %v %v", roots, err)
	}
	root := roots[2].FileID
	children, _, err := d.ListPage(ctx, c, root, "")
	if err != nil || len(children) != 2 || children[1].Size != 72 || !children[0].IsDir || !children[1].CopyBlocked || !children[0].CopyBlocked {
		t.Fatalf("群列表错误 %v %v", children, err)
	}
	file := children[1].FileID
	if _, err = (groupConfig{ID: "other", Root: group.Root}).parse(file); err == nil {
		t.Fatal("群文件跨群可见")
	}
	if link, _, err := d.DownloadInfo(ctx, c, file); err != nil || link != "https://example.org/a" {
		t.Fatalf("群下载失败 %v %v", link, err)
	}
	if _, err = d.Delete(ctx, c, []drive.FileRef{{ID: file}}); !errors.Is(err, errGroupReadOnly) {
		t.Fatal("允许删除群文件")
	}
	if _, err = d.Copy(ctx, c, []drive.FileRef{{ID: "personal"}}, root, ""); !errors.Is(err, errGroupReadOnly) {
		t.Fatal("允许写入群")
	}
	if _, err = d.Mkdir(ctx, c, root, "test"); !errors.Is(err, errGroupReadOnly) {
		t.Fatal("允许新建群目录")
	}
	if _, err = d.CreateShare(ctx, c, drive.ShareParams{FileIDs: []string{file}}); !errors.Is(err, errGroupReadOnly) {
		t.Fatal("允许群分享")
	}
	if _, err = d.Rename(ctx, c, file, "new"); !errors.Is(err, errGroupReadOnly) || calls != 2 {
		t.Fatal("只读操作触发额外请求")
	}
	if err = d.UploadOneFile(ctx, c, &model.UploadingUI{Info: model.UploadInfo{LocalFilePath: "input", ParentFileID: root}}); !errors.Is(err, errGroupReadOnly) {
		t.Fatal("允许上传")
	}
}
