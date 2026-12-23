package drive

import (
	"context"
	"errors"
)

// ChangeDriver 仅提供目录可能过期的信号，增量记录不触发任何文件操作。
type ChangeDriver interface {
	CheckChanges(context.Context, Context, string) (next string, changed bool, err error)
}

func CheckChanges(ctx context.Context, user, space, cursor string) (next string, changed bool, err error) {
	d, c, err := driverAndCtx(user, space)
	if err != nil {
		return "", false, err
	}
	watcher, ok := d.(ChangeDriver)
	if !ok || !d.Capabilities().ChangeNotice {
		return "", false, ErrNotImplemented
	}
	defer func() { err = withTokenPersist(err, c) }()
	next, changed, err = watcher.CheckChanges(ctx, c, cursor)
	if err == nil && next == "" {
		err = errors.New("网盘未返回增量游标")
	}
	return
}
