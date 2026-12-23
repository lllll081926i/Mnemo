package transfer

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mnemo-go/internal/model"
	"mnemo-go/internal/store"
)

func newWorkManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(st, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetConcurrency(1)
	t.Cleanup(m.Shutdown)
	return m
}

func TestHistoryRemovalPreservesIndependentFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader([]byte(r.URL.Path)))
	}))
	defer srv.Close()
	for _, action := range []string{"clear", "remove"} {
		t.Run(action, func(t *testing.T) {
			m := newWorkManager(t)
			names := []string{"a.txt", "a.txt.part", "a.txt.state.json"}
			var first *model.DownloadTask
			for _, name := range names {
				task, err := m.AddDownloadURL(name, srv.URL+"/"+name, nil)
				if err != nil {
					t.Fatal(err)
				}
				if first == nil {
					first = task
				}
				m.workers.Wait()
				if _, err := os.Stat(filepath.Dir(downloadWorkBase(task))); !os.IsNotExist(err) {
					t.Fatal("已完成任务残留临时目录")
				}
			}
			if action == "clear" {
				m.ClearCompleted()
			} else if err := m.Remove(first.ID); err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				data, err := os.ReadFile(filepath.Join(filepath.Dir(first.LocalPath), name))
				if err != nil || string(data) != "/"+name {
					t.Fatalf("清理记录后成品丢失或被修改：%q %v", name, err)
				}
			}
		})
	}
}

func TestDownloadWorkOwnership(t *testing.T) {
	m := newWorkManager(t)
	task := &model.DownloadTask{ID: "work", LocalPath: filepath.Join(t.TempDir(), "image")}
	base := downloadWorkBase(task)
	if err := m.prepareDownloadWork(task, ""); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{base + ".part", task.LocalPath + ".part", task.LocalPath + ".state.json"} {
		if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	removeDownloadTemp(task)
	if _, err := os.Stat(base + ".part"); !os.IsNotExist(err) {
		t.Fatal("未清理任务自己的临时文件")
	}
	for _, file := range []string{task.LocalPath + ".part", task.LocalPath + ".state.json"} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal("误删任务外文件")
		}
	}
	if err := os.Mkdir(filepath.Dir(base), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareDownloadWork(task, ""); err == nil {
		t.Fatal("占用没有归属标记的目录")
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(base), "owner"), []byte(task.ID), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(base+".part", 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareDownloadWork(task, ""); err == nil {
		t.Fatal("错误接受目录作为下载文件")
	}
	removeDownloadTemp(task)
	if info, err := os.Stat(base + ".part"); err != nil || !info.IsDir() {
		t.Fatal("误删断点位置的外部目录")
	}
}

func TestDownloadPreservesFileCreatedAfterEnqueue(t *testing.T) {
	m := newWorkManager(t)
	started, proceed := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-r.Context().Done():
			return
		case <-proceed:
			http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader([]byte("download")))
		}
	}))
	t.Cleanup(srv.Close)
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	task, err := m.AddDownloadURL("file.txt", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("未收到下载请求")
	}
	if err := os.WriteFile(task.LocalPath, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	close(proceed)
	m.workers.Wait()
	if data, err := os.ReadFile(task.LocalPath); err != nil || string(data) != "local" || m.List()[0].Status != "failed" {
		t.Fatalf("同名文件被替换或下载误判完成：%q %v %+v", data, err, m.List())
	}
}

func TestFolderSchedulingControls(t *testing.T) {
	started := make(chan struct{}, 1)
	second := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-time.After(4 * time.Second):
			}
			return
		}
		select {
		case second <- struct{}{}:
		default:
		}
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader([]byte("hello")))
	}))
	t.Cleanup(srv.Close)
	previous := downloadTestDriver
	t.Cleanup(func() { downloadTestDriver = previous })
	downloadTestDriver = &blockingURLDriver{downloadURL: srv.URL, files: map[string][]model.File{"source": {{FileID: "first", Name: "one.txt", Size: 5}, {FileID: "second", Name: "two.txt", Size: 5}}}}
	m := newWorkManager(t)
	folder, _, err := m.AddDownloadFolder("webdav:test", "webdav:test", model.File{FileID: "source", Name: "目录", IsDir: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("未启动首个子任务")
	}
	child := folderChildID(folder.ID, "first")
	if err := m.Remove(child); err == nil {
		t.Fatal("不允许单独删除子任务")
	}
	if m.Prioritize(child) != -1 {
		t.Fatal("不允许单独优先子任务")
	}
	m.Pause(folder.ID)
	select {
	case <-second:
		t.Fatal("暂停目录后仍继续调度")
	case <-time.After(800 * time.Millisecond):
	}
	m.workers.Wait()
	if len(m.List()) != 2 {
		t.Fatal("暂停不应增删子任务")
	}
	if err := m.Remove(folder.ID); err != nil || len(m.List()) != 0 {
		t.Fatalf("未移除整组记录：%v", err)
	}
}

func TestPriorityCountsIndependentTasks(t *testing.T) {
	m := newWorkManager(t)
	for _, task := range []*model.DownloadTask{{ID: "one", Status: "queued"}, {ID: "two", Status: "queued"}, {ID: "folder", IsDir: true, Status: "queued"}, {ID: "child", GroupID: "folder", Status: "queued"}} {
		m.update(task)
	}
	if m.Prioritize("unknown") != -1 || m.Prioritize("one") != 1 || m.Prioritize("one") != 0 {
		t.Fatal("暂停计数不正确")
	}
	for _, task := range m.List() {
		if (task.ID == "two") != (task.Status == "paused") {
			t.Fatalf("错误暂停范围 %+v", task)
		}
	}
}
