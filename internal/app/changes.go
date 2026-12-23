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
	checked              time.Time
	generation, revision uint64
}

// CloudRevision 在后端保存游标。双栏共享一次检查，各自刷新已展示的目录。
func (a *App) CloudRevision(user, space string) (uint64, error) {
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
		feed.cursor = ""
		feed.checked = time.Time{}
		feed.revision++
	}
	if time.Since(feed.checked) < time.Minute {
		return feed.revision, nil
	}
	ctx, cancel := context.WithTimeout(a.appContext(), 30*time.Second)
	defer cancel()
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
