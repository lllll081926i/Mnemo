package gdrive

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
)

func TestCopyRequiresFileAndWritableDestination(t *testing.T) {
	const ordinary = `{"id":"source","name":"资料","mimeType":"text/plain","capabilities":{"canCopy":true}}`
	const folder = `{"id":"dest","mimeType":"application/vnd.google-apps.folder","capabilities":{"canAddChildren":true}}`
	for _, test := range []struct {
		name, source, destination, receipt string
		ok                                 bool
	}{
		{"普通文件", ordinary, folder, `{"id":"copy","parents":["dest"]}`, true},
		{"复制权限不足", strings.Replace(ordinary, "true", "false", 1), folder, "", false},
		{"目标只读", ordinary, strings.Replace(folder, "true", "false", 1), "", false},
		{"目录", strings.Replace(ordinary, "text/plain", folderMIME, 1), folder, "", false},
		{"快捷方式", strings.Replace(ordinary, "text/plain", shortcutMIME, 1), folder, "", false},
		{"目标目录错误", ordinary, folder, `{"id":"copy","parents":["elsewhere"]}`, false},
		{"没有新 ID", ordinary, folder, `{"id":"source","parents":["dest"]}`, false},
		{"缺少回执", ordinary, folder, `{}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			useTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("supportsAllDrives") != "true" {
					t.Fatal("未声明共享盘支持")
				}
				switch r.URL.Path {
				case "/drive/v3/files/source":
					return response(r, 200, test.source), nil
				case "/drive/v3/files/dest":
					return response(r, 200, test.destination), nil
				case "/drive/v3/files/source/copy":
					var payload item
					if test.receipt == "" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Name != "资料" || !slices.Equal(payload.Parents, []string{"dest"}) {
						t.Fatal("不应提交复制或目标不符")
					}
					return response(r, 200, test.receipt), nil
				default:
					t.Fatalf("意外路径 %s", r.URL.Path)
				}
				return nil, nil
			})
			ids, err := (&Driver{}).Copy(t.Context(), account(), []drive.FileRef{{ID: "source"}}, "dest", "")
			if (err == nil) != test.ok || test.ok && !slices.Equal(ids, []string{"copy"}) || !test.ok && len(ids) > 0 {
				t.Fatalf("复制回执 %v，错误 %v", ids, err)
			}
		})
	}
}

func TestExportNativeDocuments(t *testing.T) {
	for kind, ext := range map[string]string{"document": "docx", "spreadsheet": "xlsx", "presentation": "pptx"} {
		t.Run(kind, func(t *testing.T) {
			allowed := true
			raw := item{MIME: "application/vnd.google-apps." + kind, ID: "source"}
			raw.Capabilities.CanDownload = &allowed
			if got := mapItem(account(), raw); !slices.Equal(got.ExportFormats, []string{ext, "pdf"}) || !got.CopyBlocked {
				t.Fatalf("导出能力错误 %+v", got)
			}
			size := 9 << 20
			useTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/drive/v3/files/source" {
					data, _ := json.Marshal(raw)
					return response(r, 200, string(data)), nil
				}
				if !allowed || r.Method != http.MethodGet || r.URL.Path != "/drive/v3/files/source/export" {
					t.Fatal("不应导出，或导出路径错误")
				}
				media := r.URL.Query().Get("mimeType")
				signature := "PK\x03\x04"
				if media == "application/pdf" {
					signature = "%PDF-"
				} else if media != exportTypes[ext] {
					t.Fatal("导出格式错误")
				}
				res := response(r, 200, signature+strings.Repeat("x", size-len(signature)))
				res.Header.Set("Content-Type", media)
				return res, nil
			})
			export := func(format string, success bool) {
				t.Helper()
				data, err := (&Driver{}).ExportFile(t.Context(), account(), "source", format)
				if (err == nil) != success || success && len(data) != size || !success && len(data) > 0 {
					t.Fatalf("导出 %s 结果大小 %d，错误 %v", format, len(data), err)
				}
			}
			export(ext, true)
			size = 100
			export("pdf", true)
			export("unknown", false)
			size = (10 << 20) + 1
			export("pdf", false)
			allowed = false
			export(ext, false)
		})
	}
}
