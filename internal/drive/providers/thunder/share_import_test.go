package thunder

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"mnemo-go/internal/model"
)

func TestThunderShareRejectsAmbiguousTargets(t *testing.T) {
	for _, mapping := range []string{`{}`, `{"a":"a"}`, `{"b":"a"}`, `{"a":"new","b":"new"}`, `{"a":"changed","b":"changed"}`, `{"a":"changed"}`} {
		items := []model.ShareImportItem{{SourceID: "a", TaskID: "job", TargetID: "new"}, {SourceID: "b", TaskID: "job"}}
		restoreResponse{Phase: "PHASE_TYPE_COMPLETE", Trace: json.RawMessage(mapping)}.apply(items)
		for _, item := range items {
			if item.Status != "unknown" || item.TargetID != "" {
				t.Fatalf("未确认的目标不应完成 %s %+v", mapping, items)
			}
		}
	}
}

func TestThunderSharePreviewAndTask(t *testing.T) {
	writes := 0
	mockHTTP(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/drive/v1/share":
			if r.Method != "GET" || r.URL.Query().Get("pass_code") != "1234" {
				t.Fatal("预览应仅执行读取")
			}
			if r.URL.Query().Get("page_token") == "" {
				return response(r, 200, `{"share_status":"OK","files":[{"id":"a","kind":"drive#folder","name":"文档"}],"pass_code_token":"pass","next_page_token":"next"}`), nil
			}
			return response(r, 200, `{"files":[{"id":"b","kind":"drive#file","size":"50","name":"资料.txt"}]}`), nil
		case "/drive/v1/share/restore":
			writes++
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["parent_id"] != "" || data["pass_code_token"] != "pass" || data["specify_parent_id"] != true {
				t.Fatal("转存目标错误")
			}
			return response(r, 200, `{"restore_task_id":"job"}`), nil
		case "/drive/v1/tasks/job":
			return response(r, 200, `{"id":"job","phase":"PHASE_TYPE_COMPLETE","trace_file_ids":{"a":["new-a"]}}`), nil
		}
		return nil, fmt.Errorf("意外请求 %s", r.URL.Path)
	})
	c := accountFor("share-import")
	d := &Driver{}
	s, err := d.ImportShareSession(t.Context(), c, "https://pan.xunlei.com/s/abc?pwd=1234", "")
	if err != nil || len(s.Files) != 2 || !s.Files[0].IsDir || s.Files[1].Size != 50 || writes != 0 {
		t.Fatalf("预览错误 %v %v", s, err)
	}
	items, err := d.SaveShareReceipt(t.Context(), c, s, []string{"a", "b"}, RootID)
	if err != nil || items[0].Status != "submitted" || items[1].TaskID != "job" {
		t.Fatalf("提交错误 %v %v", items, err)
	}
	checked, err := d.VerifyShareReceipt(t.Context(), c, items)
	if err != nil || checked[0].Status != "completed" || checked[0].TargetID != "new-a" || checked[1].Status != "unknown" || writes != 1 {
		t.Fatalf("回执错误 %v %v", checked, err)
	}
}
