package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"mnemo-go/internal/store"
)

func trashTestApp(t *testing.T, provider, kind string) (*App, string, string) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	user, space := model.BuildUserID(provider, "qa"), model.BuildDriveID(provider, "space")
	token := &model.TokenInfo{UserID: user, AccessToken: "test", ProviderDriveType: kind, TokenFrom: provider, DefaultDriveID: space}
	if provider == "aliopen" {
		token.RefreshToken = `{"access_token":"test","drive_id":"space","backup_drive_id":"backup","resource_drive_id":"resource"}`
	}
	if err := s.SaveAccount(&model.Account{UserID: user, DriveID: space, Token: token}); err != nil {
		t.Fatal(err)
	}
	old := netx.TestTransportHook
	drive.SetDeletionJournal(s)
	drive.SetTokenResolver(func(u, d string) (*model.TokenInfo, error) {
		if u != user || d != space {
			return nil, fmt.Errorf("非预期账号")
		}
		acc, err := s.GetAccount(user)
		if err != nil {
			return nil, err
		}
		return acc.Token, nil
	})
	t.Cleanup(func() { netx.TestTransportHook = old; drive.SetTokenResolver(nil); drive.SetDeletionJournal(nil) })
	return &App{store: s}, user, space
}

func TestManagedTrashRoundTrip(t *testing.T) {
	for _, p := range []string{"onedrive", "aliopen"} {
		t.Run(p, func(t *testing.T) {
			a, u, s := trashTestApp(t, p, "business")
			fileID, binID := "f", "bin"
			if p == "aliopen" {
				driver := drive.New(p).(drive.ManagedTrashDriver)
				invalid := drive.Context{Token: &model.TokenInfo{RefreshToken: "{\"access_token\":\"test\",\"drive_id\":\"resource\",\"resource_drive_id\":\"resource\"}"}}
				if _, err := driver.ManagedTrashRoot(t.Context(), invalid, "b:f"); err == nil {
					t.Fatal("缺少备份盘标识时错误使用资源盘")
				}
				fileID = "r:f"
				binID = "r:bin"
			}
			folder, parent := "", "root"
			conflict, lostReply, offline := false, false, false
			moves := 0
			netx.TestTransportHook = favoriteTestTransport(func(req *http.Request) (*http.Response, error) {
				var data map[string]any
				if req.Body != nil && req.Method != http.MethodGet {
					if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
						t.Fatal(err)
					}
				}
				if offline {
					return nil, fmt.Errorf("读取失败")
				}
				var result any
				item := func(id string) map[string]any {
					name, dir, at := "同名.txt", false, parent
					if id == "bin" {
						name, dir, at = folder, true, "root"
					}
					if id == "root" {
						name, dir, at = "根目录", true, ""
					}
					if p == "aliopen" {
						return map[string]any{"file_id": id, "name": name, "type": map[bool]string{true: "folder", false: "file"}[dir], "parent_file_id": at}
					}
					return map[string]any{"id": id, "name": name, "parentReference": map[string]string{"id": at, "driveId": "space"}, map[bool]string{true: "folder", false: "file"}[dir]: map[string]any{}}
				}
				list := func(dir string) []any {
					items := []any{}
					if dir == parent {
						items = append(items, item("f"))
					}
					if conflict && dir == "root" {
						items = append(items, item("other"))
					}
					return items
				}
				if p == "aliopen" {
					if data["drive_id"] != "resource" {
						t.Fatalf("资源盘串到其他空间 %+v", data)
					}
					switch req.URL.Path {
					case "/adrive/v1.0/openFile/recyclebin/trash":
						parent = "native"
						result = item("f")
					case "/adrive/v1.0/openFile/get":
						result = item(data["file_id"].(string))
					case "/adrive/v1.0/openFile/create":
						if data["parent_file_id"] != "root" || data["check_name_mode"] != "refuse" {
							t.Fatal(data)
						}
						folder = data["name"].(string)
						result = item("bin")
					case "/adrive/v1.0/openFile/list":
						result = map[string]any{"items": list(data["parent_file_id"].(string))}
					case "/adrive/v1.0/openFile/move":
						if data["check_name_mode"] != "refuse" || data["file_id"] != "f" {
							t.Fatal(data)
						}
						parent = data["to_parent_file_id"].(string)
						moves++
						result = item("f")
					default:
						t.Fatalf("非预期接口 %s", req.URL.Path)
					}
				} else {
					path := strings.TrimPrefix(req.URL.Path, "/v1.0/me/drive/")
					switch {
					case req.Method == "DELETE" && path == "items/f":
						parent = "native"
						result = item("f")
					case req.Method == "POST" && path == "items/root/children":
						if data["@microsoft.graph.conflictBehavior"] != "fail" {
							t.Fatal(data)
						}
						folder = data["name"].(string)
						result = item("bin")
					case req.Method == "PATCH" && path == "items/f":
						if data["@microsoft.graph.conflictBehavior"] != "fail" {
							t.Fatal(data)
						}
						parent = data["parentReference"].(map[string]any)["id"].(string)
						moves++
						result = item("f")
					case req.Method != "GET":
						t.Fatal(req.Method, path)
					case strings.HasSuffix(path, "/children"):
						result = map[string]any{"value": list(strings.TrimSuffix(strings.TrimPrefix(path, "items/"), "/children"))}
					default:
						result = item(strings.TrimPrefix(path, "items/"))
					}
				}
				if lostReply && moves == 2 {
					lostReply = false
					offline = true
					return nil, fmt.Errorf("回执丢失")
				}
				body, _ := json.Marshal(result)
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
			})
			change := func(action string) error { return a.ChangeManagedTrash(u, s, action, []string{fileID}) }
			if err := change("restore"); err == nil {
				t.Fatal("无记录时允许还原")
			}
			if err := change("put"); err != nil {
				t.Fatal(err)
			}
			if parent != "bin" || moves != 1 || folder == "" {
				t.Fatal(parent, moves, folder)
			}
			if _, err := a.TrashFiles(u, s, []string{binID}); err == nil {
				t.Fatal("直接删除了有待还原文件的回收站")
			}
			if _, err := a.DeleteFiles(u, s, []string{fileID}); err == nil {
				t.Fatal("直接删除了待还原文件")
			}
			if err := a.ClearDeletionHistory(u, s); err != nil {
				t.Fatal(err)
			}
			rows, err := a.ListManagedTrash(u, s)
			if err != nil || len(rows) != 1 || rows[0].BinID != binID || rows[0].Status != "stored" {
				t.Fatal(rows, err)
			}
			bins, err := drive.ManagedTrashFolders(u, s)
			if err != nil || !bins[binID] {
				t.Fatal(bins, err)
			}
			if native, err := a.ListDeletionHistory(u, s); err != nil || len(native) > 0 {
				t.Fatal(native, err)
			}
			conflict = true
			if err := change("restore"); err == nil || !strings.Contains(err.Error(), "同名") || moves != 1 {
				t.Fatal(err, moves)
			}
			conflict = false
			lostReply = true
			if err := change("restore"); err == nil || moves != 2 {
				t.Fatal(err, moves)
			}
			rows, err = a.ListManagedTrash(u, s)
			if err != nil || len(rows) != 1 || rows[0].Status != "unverified" {
				t.Fatal(rows, err)
			}
			offline = false
			if err := change("restore"); err != nil || moves != 2 || parent != "root" {
				t.Fatal(err, moves, parent)
			}
			if rows, err = a.ListManagedTrash(u, s); err != nil || len(rows) != 0 {
				t.Fatal(rows, err)
			}
			if err := change("put"); err != nil {
				t.Fatal(err)
			}
			if err := change("native"); err != nil || parent != "native" {
				t.Fatal(parent, err)
			}
			if rows, err = a.ListManagedTrash(u, s); err != nil || len(rows) != 0 {
				t.Fatal(rows, err)
			}
			if rows, err = a.ListDeletionHistory(u, s); err != nil || len(rows) != 1 || rows[0].Status != "deleted" || rows[0].ParentID != binID {
				t.Fatal(rows, err)
			}
			if err := change("native"); err == nil {
				t.Fatal("允许重复移入原生回收站")
			}
		})
	}
}

func TestCloudDeletedItemsRequirePersonalGraphConfirmation(t *testing.T) {
	a, u, s := trashTestApp(t, "onedrive", "personal")
	netx.TestTransportHook = favoriteTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" {
			t.Fatal("核对误发写入")
		}
		var body string
		switch req.URL.Path {
		case "/v1.0/me/drive/root/delta":
			body = `{"value":[],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/changes"}`
		case "/v1.0/changes":
			body = `{"value":[{"id":"item","deleted":{}},{"id":"old","deleted":{}},{"id":"gone","deleted":{"state":"hardDeleted"}},{"id":"live","deleted":{}}],"@odata.deltaLink":"https://graph.microsoft.com/v1.0/next"}`
		case "/v1.0/me/drive/items/item":
			if req.URL.Query().Get("includeDeletedItems") != "true" {
				t.Fatal(req.URL)
			}
			body = `{"id":"item","name":"其他设备.txt","deleted":{},"parentReference":{"driveId":"space","id":"folder"}}`
		case "/v1.0/me/drive/items/live":
			body = `{"id":"live","name":"仍存在"}`
		case "/v1.0/me/drive/items/old":
			body = `{"id":"other","name":"错误对象","deleted":{}}`
		default:
			t.Fatal(req.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := a.CloudRevision(u, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := a.changeFeeds.Load(changeKey{u, s})
	raw.(*changeFeed).checked = time.Time{}
	if n, err := a.CheckCloudDeletions(u, s); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	rows, err := a.ListDeletionHistory(u, s)
	if err != nil || len(rows) != 1 || rows[0].Name != "其他设备.txt" || rows[0].Status != "cloud_deleted" {
		t.Fatal(rows, err)
	}
	if n, err := a.CheckCloudDeletions(u, s); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
