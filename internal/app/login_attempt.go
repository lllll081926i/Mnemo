package app

import (
	"context"
	"errors"
	"time"
)

func (a *App) beginLogin(id string) (context.Context, func(), error) {
	ctx, cancel := context.WithCancel(a.appContext())
	if id == "" {
		return ctx, cancel, nil
	}
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginAttempts == nil {
		a.loginAttempts = make(map[string]context.CancelFunc)
	}
	if _, found := a.loginAttempts[id]; found {
		cancel()
		return nil, nil, errors.New("此授权请求已取消或正在进行")
	}
	a.loginAttempts[id] = cancel
	return ctx, func() {
		a.loginMu.Lock()
		defer a.loginMu.Unlock()
		cancel()
		delete(a.loginAttempts, id)
	}, nil
}

// CancelProviderLogin 取消指定授权，允许取消消息先于登录消息到达。
func (a *App) CancelProviderLogin(id string) {
	if id == "" {
		return
	}
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if cancel, ok := a.loginAttempts[id]; ok {
		if cancel != nil {
			cancel()
		}
		return
	}
	if a.loginAttempts == nil {
		a.loginAttempts = make(map[string]context.CancelFunc)
	}
	a.loginAttempts[id] = nil
	time.AfterFunc(time.Minute, func() {
		a.loginMu.Lock()
		defer a.loginMu.Unlock()
		if a.loginAttempts[id] == nil {
			delete(a.loginAttempts, id)
		}
	})
}
