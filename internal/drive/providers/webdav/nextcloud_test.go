package webdav

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

const davRoot = "/cloud/remote.php/dav/files/alice/"
const trashCollection = "/cloud/remote.php/dav/trashbin/alice/trash/"

func davResponse(href, props string) string {
	return "<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>" + props + "</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>"
}

func multistatus(w http.ResponseWriter, rows string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(207)
	_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:nc="http://nextcloud.org/ns">`+rows+"</d:multistatus>")
}

func TestNextcloudAccountDiscoveryAndActions(t *testing.T) {
	var disabled atomic.Bool
	var writes atomic.Int32
	const collection = "<d:resourcetype><d:collection/></d:resourcetype>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "PROPFIND " + davRoot:
			multistatus(w, davResponse(davRoot, collection))
		case "GET /cloud/ocs/v2.php/cloud/capabilities":
			if r.Header.Get("OCS-APIRequest") != "true" {
				t.Error("缺少 OCS 请求头")
			}
			if disabled.Load() {
				w.WriteHeader(403)
				return
			}
			_, _ = io.WriteString(w, `{"ocs":{"meta":{"status":"ok","statuscode":200},"data":{"version":{"major":30},"capabilities":{"files":{"undelete":true},"files_sharing":{"api_enabled":true,"public":{"enabled":true}}}}}}`)
		case "PROPFIND " + trashCollection:
			rows := davResponse(trashCollection, collection)
			if r.Header.Get("Depth") == "1" {
				rows += davResponse(trashCollection+"one.d100", "<nc:trashbin-filename>one</nc:trashbin-filename><nc:trashbin-deletion-time>100</nc:trashbin-deletion-time>")
			}
			multistatus(w, rows)
		case "SEARCH /cloud/remote.php/dav/":
			data, _ := io.ReadAll(r.Body)
			body := string(data)
			if !strings.Contains(body, "<d:href>/files/alice</d:href>") {
				t.Error("搜索范围错误")
			}
			if strings.Contains(body, "mnemo-capability-check") {
				multistatus(w, "")
				return
			}
			if !strings.Contains(body, "a&amp;b") {
				t.Error("搜索文本未编码")
			}
			multistatus(w, davResponse(davRoot+"images/a%26b.png", "<d:getcontentlength>123</d:getcontentlength>")+davResponse("/cloud/remote.php/dav/files/bob/a%26b.png", ""))
		case "POST /cloud/ocs/v2.php/apps/files_sharing/api/v1/shares":
			writes.Add(1)
			if r.FormValue("shareType") != "3" || r.FormValue("permissions") != "1" || r.FormValue("path") != "/doc.txt" || r.FormValue("password") != "example" || r.FormValue("expireDate") != "2099-12-23" {
				t.Error("公开分享参数错误")
			}
			_, _ = fmt.Fprintf(w, `{"ocs":{"meta":{"status":"ok","statuscode":100},"data":{"id":"55","url":"http://%s/cloud/s/abc"}}}`, r.Host)
		case "MOVE " + trashCollection + "one.d100":
			writes.Add(1)
			if r.Header.Get("Destination") != "http://"+r.Host+"/cloud/remote.php/dav/trashbin/alice/restore/one.d100" || r.Header.Get("Overwrite") != "F" {
				t.Error("恢复路径错误")
			}
			w.WriteHeader(201)
		default:
			t.Errorf("意外请求 %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	conn := &model.ConnConfig{Endpoint: srv.URL + davRoot}
	driver := &Driver{}
	if err := driver.ValidateConnection(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	c := drive.Context{UserID: "webdav:test", DriveID: "webdav:drive", Token: &model.TokenInfo{Conn: conn}}
	caps := driver.AccountCapabilities(c).Overrides
	if !caps["search"] || !caps["trashView"] || !caps["trashRestore"] || !caps["createShare"] || caps["permanentDelete"] || writes.Load() != 0 {
		t.Fatalf("探测结果错误 %+v", caps)
	}
	found, err := driver.Search(t.Context(), c, "a&b")
	if err != nil || len(found) != 1 || found[0].FileID != "/images/a&b.png" || found[0].ParentFileID != "/images" || found[0].Size != 123 {
		t.Fatalf("搜索结果错误 %+v %v", found, err)
	}
	trash, err := driver.ListTrash(t.Context(), c, nil)
	if err != nil || len(trash) != 1 || trash[0].FileID != "trash:one.d100" || trash[0].Name != "one" {
		t.Fatalf("回收站错误 %+v %v", trash, err)
	}
	ids, err := driver.Restore(t.Context(), c, []string{trash[0].FileID})
	if err != nil || len(ids) != 1 {
		t.Fatalf("恢复失败 %v", err)
	}
	params := drive.ShareParams{FileIDs: []string{"/doc.txt"}, Password: "example", Expiration: "2099-12-23T01:00:00Z"}
	share, err := driver.CreateShare(t.Context(), c, params)
	if err != nil || share.ShareID != "55" || share.ShareURL != srv.URL+"/cloud/s/abc" {
		t.Fatalf("创建分享失败 %+v %v", share, err)
	}
	disabled.Store(true)
	if _, err := driver.CreateShare(t.Context(), c, params); err == nil {
		t.Fatal("分享服务关闭后不应继续创建")
	}
	if _, err := driver.Trash(t.Context(), c, []string{"/doc.txt"}); err == nil {
		t.Fatal("回收站关闭后不应降级为删除")
	}
	if _, err := driver.Restore(t.Context(), c, ids); err == nil {
		t.Fatal("回收站关闭后不应继续恢复")
	}
	if writes.Load() != 2 {
		t.Fatal("错误发出写请求")
	}
	if err := driver.ValidateConnection(t.Context(), conn); err != nil || len(driver.AccountCapabilities(c).Overrides) != 0 {
		t.Fatalf("服务探测失败未回退为普通挂载 %v", err)
	}
}

func TestGenericDAVAndSubfolderHaveNoAccountExtensions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "0" {
			t.Errorf("普通挂载发出意外请求 %s", r.Method)
		}
		multistatus(w, davResponse(r.URL.Path, "<d:resourcetype><d:collection/></d:resourcetype>"))
	}))
	defer srv.Close()
	for _, mount := range []string{"/dav/", davRoot + "private/"} {
		conn := &model.ConnConfig{Endpoint: srv.URL + mount, DAVSearch: true, DAVTrash: true, DAVPublicShare: true}
		driver := &Driver{}
		if err := driver.ValidateConnection(t.Context(), conn); err != nil {
			t.Fatal(err)
		}
		if conn.DAVSearch || conn.DAVTrash || conn.DAVPublicShare {
			t.Fatal("不能信任表单传入的服务能力")
		}
	}
}
