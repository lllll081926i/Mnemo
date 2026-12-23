package ilanzou

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func TestShareChecksRemoteIdentity(t *testing.T) {
	const link = "https://www.ilanzou.com/s/abc"
	state := "wrong"
	posts := 0
	c := serveILanzou(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/proved/share/url":
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["fileIds"] != "7" || data["folderIds"] != "8" || data["term"] != float64(7) {
				t.Errorf("分享对象错误 %v", data)
			}
			posts++
			fmt.Fprintf(w, `{"code":200,"shareUrl":%q}`, link)
		case "/proved/record/share/list":
			if state == "removed" {
				fmt.Fprint(w, `{"code":200,"list":[]}`)
				return
			}
			if state == "missing" {
				fmt.Fprintf(w, `{"code":200,"list":[{"shareId":"555","shareUrl":%q,"fileIds":"7","folderIds":"8","code":"aB12","term":7}]}`, link)
				return
			}
			ids := "7"
			if state == "wrong" {
				ids = "6"
			}
			fmt.Fprintf(w, `{"code":200,"list":[{"shareId":"555","shareUrl":%q,"fileIds":%q,"folderIds":"8","code":"aB12","term":7,"status":0}]}`, link, ids)
		case "/proved/share/cancel":
			var data map[string]string
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["shareIds"] != "555" {
				t.Errorf("分享 ID 错误 %v", data)
			}
			posts++
			if state == "cancel" {
				state = "removed"
			}
			fmt.Fprint(w, `{"code":200}`)
		default:
			t.Errorf("意外路径 %s", r.URL.Path)
		}
	})
	c.UserID = "user"
	d := &Driver{}
	isFile, isFolder := false, true
	p := drive.ShareParams{FileIDs: []string{"7", "8"}, Password: "aB12", Expiration: "7"}
	if _, err := d.CreateShare(t.Context(), c, p); err == nil || posts != 0 {
		t.Fatal("未确认对象类型仍提交")
	}
	p.FileRefs = []drive.FileRef{{ID: "7", IsDir: &isFile}, {ID: "8", IsDir: &isFolder}}
	if _, err := d.CreateShare(t.Context(), c, p); err == nil {
		t.Fatal("分享对象错误仍确认")
	}
	state = "missing"
	if _, err := d.CreateShare(t.Context(), c, p); err == nil {
		t.Fatal("缺少分享状态仍确认")
	}
	state = "active"
	share, err := d.CreateShare(t.Context(), c, p)
	if err != nil || share.ShareID != "555" || share.ShareURL != link {
		t.Fatalf("创建分享 %v %v", share, err)
	}
	entry := model.ShareHistoryEntry{AccountID: c.UserID, DriveID: c.DriveID, ShareURL: link, ShareID: "77"}
	if err := d.CancelShare(t.Context(), c, entry); err == nil || posts != 3 {
		t.Fatal("分享 ID 不符仍取消")
	}
	entry.ShareID = "555"
	if err := d.CancelShare(t.Context(), c, entry); err == nil {
		t.Fatal("取消后仍存在却确认成功")
	}
	state = "cancel"
	if err := d.CancelShare(t.Context(), c, entry); err != nil {
		t.Fatal(err)
	}
}
