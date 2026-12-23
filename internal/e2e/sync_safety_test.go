package e2e

import (
	"context"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/store"
	syncengine "mnemo-go/internal/sync"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncProtectsUnpairedFilesAndExposesConflictDeletes(t *testing.T) {
	for _, direction := range []string{"push", "two-way"} {
		t.Run(direction, func(t *testing.T) {
			remote, local := t.TempDir(), t.TempDir()
			endpoint, stop := startWebDAV(t, remote)
			defer stop()
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			uid := model.BuildUserID("webdav", "review")
			did := model.BuildDriveID("webdav", "review")
			tok := &model.TokenInfo{TokenFrom: model.ProviderWebdav, UserID: uid, Conn: &model.ConnConfig{Endpoint: endpoint, RootPath: "/"}}
			drive.SetTokenResolver(func(string, string) (*model.TokenInfo, error) { return tok, nil })
			defer drive.SetTokenResolver(nil)
			cfg := syncengine.Config{ID: "review", UserID: uid, DriveID: did, LocalDir: local, RemoteDir: "/", Direction: direction, DeletePropagation: true}
			write := func(dir, name, content string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(local, "a.txt", "local")
			write(local, "b.txt", "test")
			if direction == "push" {
				write(remote, "only-remote.txt", "only remote")
			} else {
				write(local, "c.txt", "local c")
			}
			eng := syncengine.NewEngine(nil, syncengine.WithSnapshotStore(st))
			ctx := context.Background()
			plan, err := eng.Preview(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range plan.Changes {
				if c.Action != "upload" {
					t.Fatal(c)
				}
			}
			if err = eng.ExecutePlan(ctx, cfg, plan.Token, nil); err != nil {
				t.Fatal(err)
			}
			if direction == "two-way" {
				if err = os.Rename(filepath.Join(local, "c.txt"), filepath.Join(t.TempDir(), "backup.txt")); err != nil {
					t.Fatal(err)
				}
				write(remote, "c.txt", "edited remote")
			}
			plan, err = eng.Preview(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if direction == "push" {
				if len(plan.Changes) != 0 {
					t.Fatalf("网盘独有文件进入同步计划: %+v", plan.Changes)
				}
				if err := eng.Run(ctx, cfg); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(filepath.Join(remote, "only-remote.txt")); err != nil || string(data) != "only remote" {
					t.Fatal("网盘独有文件丢失", err)
				}
			} else {
				if len(plan.Changes) != 1 || plan.Changes[0].Resolutions["local"].Action != "delete-remote" || plan.Changes[0].Resolutions["keep-both"].Action != "download" {
					t.Fatal(plan)
				}
				cfg.ConflictPolicy = "local"
				if err = eng.Run(ctx, cfg); err == nil {
					t.Fatal("自动同步跳过了删除确认")
				}
				if _, err = os.Stat(filepath.Join(remote, "c.txt")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
