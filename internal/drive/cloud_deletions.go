package drive

import (
	"context"
	"errors"
	"time"

	"mnemo-go/internal/model"
)

type deletionObserverKey struct{}

// 仅在整轮增量读取成功后接收候选 ID。通知本身不证明项目可恢复。
func WithDeletionObserver(ctx context.Context, observe func([]string)) context.Context {
	return context.WithValue(ctx, deletionObserverKey{}, observe)
}

func ObserveDeletedIDs(ctx context.Context, ids []string) {
	if observe, ok := ctx.Value(deletionObserverKey{}).(func([]string)); ok && len(ids) > 0 {
		observe(ids)
	}
}

type CloudDeletionChecker interface {
	CheckDeletedItem(context.Context, Context, string) (*model.File, error)
}

func ConfirmCloudDeletions(ctx context.Context, user, space string, generation uint64, ids []string) (count int, err error) {
	d, c, err := driverAndCtx(user, space)
	if err != nil {
		return 0, err
	}
	checker, ok := d.(CloudDeletionChecker)
	if !ok || c.Token == nil || c.Token.LoginGeneration != generation {
		return 0, NotSupported("当前账号无法核对云端删除")
	}
	defer func() { err = withTokenPersist(err, c) }()
	journal := deletionJournal()
	if journal == nil {
		return 0, errors.New("删除记录存储未就绪")
	}
	release, err := lockDeletionItems(ctx, c, ids)
	if err != nil {
		return 0, err
	}
	defer release()
	records, err := journal.ListDeletionRecords(user, space)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, r := range records {
		if r.IDKind == "driveItem" && r.Status != "restored" {
			seen[r.FileID] = true
		}
	}
	var updates []model.DeletionRecord
	for _, id := range ids {
		if seen[id] || id == "" {
			continue
		}
		seen[id] = true
		item, e := checker.CheckDeletedItem(ctx, c, id)
		if e != nil {
			return 0, e
		}
		if item == nil || item.FileID != id || item.Name == "" {
			continue
		}
		updates = append(updates, model.DeletionRecord{
			UserID: user, DriveID: space, FileID: id, ParentID: item.ParentFileID, Name: item.Name, Size: item.Size, IsDir: item.IsDir,
			IDKind: "driveItem", ProviderType: c.Token.ProviderDriveType, Status: "cloud_deleted", DeletedAt: time.Now().Unix(),
		})
	}
	if len(updates) == 0 {
		return 0, nil
	}
	if tokenReplacedInStore(c) {
		return 0, errors.New("账号状态已更新，请重新核对")
	}
	if err := journal.SaveDeletionRecords(updates); err != nil {
		return 0, err
	}
	return len(updates), nil
}
