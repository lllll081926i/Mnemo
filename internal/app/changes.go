package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"mnemo-go/internal/drive"
)

type changeKey struct{ user, space string }
type changeFeed struct {
	mu                   sync.Mutex
	cursor               string
	deletedIDs           []string
	checked              time.Time
	generation, revision uint64
}

// CloudRevision 在后端保存游标。双栏共享一次检查，各自刷新已展示的目录。
func (a *App) CloudRevision(user, space string) (uint64, error) {
	return a.cloudRevision(user, space, false)
}

func (a *App) cloudRevision(user, space string, manual bool) (uint64, error) {
	st, err := a.storeOrError()
	if err != nil {
		return 0, err
	}
	account, err := st.GetAccount(user)
	if err != nil || account.Token == nil || account.DriveID != space {
		return 0, errors.New("无法检查该网盘空间")
	}
	entry, _ := a.changeFeeds.LoadOrStore(changeKey{user, space}, &changeFeed{})
	feed := entry.(*changeFeed)
	feed.mu.Lock()
	defer feed.mu.Unlock()
	if feed.generation != account.Token.LoginGeneration {
		feed.generation = account.Token.LoginGeneration
		feed.deletedIDs = nil
		feed.cursor = ""
		feed.checked = time.Time{}
		feed.revision++
	}
	if time.Since(feed.checked) < time.Minute && (!manual || feed.cursor == "" || time.Since(feed.checked) < 5*time.Second) {
		return feed.revision, nil
	}
	ctx, cancel := context.WithTimeout(a.appContext(), 30*time.Second)
	defer cancel()
	ctx = drive.WithDeletionObserver(ctx, func(ids []string) {
		feed.deletedIDs = append(feed.deletedIDs, ids...)
		if len(feed.deletedIDs) > 20 {
			feed.deletedIDs = feed.deletedIDs[len(feed.deletedIDs)-20:]
		}
	})
	next, changed, err := drive.CheckChanges(ctx, user, space, feed.cursor)
	feed.checked = time.Now()
	if err != nil {
		if feed.cursor != "" {
			feed.revision++
		}
		feed.cursor = ""
		return feed.revision, err
	}
	if changed {
		feed.revision++
	}
	feed.cursor = next
	return feed.revision, nil
}

// CheckCloudDeletions 按当前会话的最近增量记录核对，避免枚举整个网盘。
func (a *App) CheckCloudDeletions(user, space string) (int, error) {
	if _, err := a.cloudRevision(user, space, true); err != nil {
		return 0, err
	}
	entry, ok := a.changeFeeds.Load(changeKey{user, space})
	if !ok {
		return 0, errors.New("账号已切换，请刷新回收站")
	}
	feed := entry.(*changeFeed)
	feed.mu.Lock()
	defer feed.mu.Unlock()
	if len(feed.deletedIDs) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(a.appContext(), 30*time.Second)
	defer cancel()
	count, err := drive.ConfirmCloudDeletions(ctx, user, space, feed.generation, feed.deletedIDs)
	if err == nil {
		feed.deletedIDs = nil
	}
	return count, err
}
