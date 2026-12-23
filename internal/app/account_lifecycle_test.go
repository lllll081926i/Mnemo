package app

import (
	"io"
	"mnemo-go/internal/sync"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"mnemo-go/internal/store"
)

func TestAccountRefreshRemovalAndBackoff(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const user = "thunder_features"
	const space = "features"
	token := &model.TokenInfo{UserID: user, TokenFrom: model.ProviderThunder, AccessToken: "features-access", RefreshToken: `{"refresh_token":"features-refresh","device_id":"0123456789abcdef0123456789abcdef","user_id":"features"}`}
	if err := st.SaveAccount(&model.Account{UserID: user, DriveID: space, Token: token}); err != nil {
		t.Fatal(err)
	}
	drive.SetTokenResolver(func(userID, driveID string) (*model.TokenInfo, error) {
		if userID != user || driveID != space {
			t.Fatalf("迅雷能力使用了错误账号: %s %s", userID, driveID)
		}
		account, err := st.GetAccount(userID)
		if err != nil {
			return nil, err
		}
		return account.Token, nil
	})
	drive.SetTokenUpdater(func(userID, driveID string, fresh *model.TokenInfo) error {
		_, err := st.UpdateAccountSession(userID, fresh.LoginGeneration, func(a *model.Account) { a.Token = fresh })
		return err
	})
	previous := netx.TestTransportHook
	t.Cleanup(func() { drive.SetTokenResolver(nil); drive.SetTokenUpdater(nil); netx.TestTransportHook = previous })
	application := &App{store: st}
	calls := 0
	netx.TestTransportHook = favoriteTestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"rate limit"}`)), Request: request}, nil
	})
	if _, err = application.RefreshAccountNow(user); err == nil {
		t.Fatal("未报告限流")
	}
	before := calls
	if _, err = application.RefreshAccountNow(user); err == nil || calls != before {
		t.Fatal("冷却期不得请求或报告成功")
	}
	application = &App{store: st}
	netx.TestTransportHook = favoriteTestTransport(func(request *http.Request) (*http.Response, error) {
		if err := application.RemoveAccount(user); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"quota":{"limit":"100","usage":"25"}}`)), Request: request}, nil
	})
	if _, err = application.RefreshAccount(user); err == nil {
		t.Fatal("账号移除后刷新仍成功")
	}
	if got, _ := st.GetAccount(user); got != nil {
		t.Fatal("迟到响应恢复了已移除账号")
	}
}

func TestCancelLoginIsAttemptScoped(t *testing.T) {
	a := &App{}
	ctx, end, err := a.beginLogin("first")
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	other, finish, err := a.beginLogin("second")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	a.CancelProviderLogin("first")
	if ctx.Err() == nil || other.Err() != nil {
		t.Fatal("取消未隔离")
	}
	a.CancelProviderLogin("early")
	if _, _, err := a.beginLogin("early"); err == nil {
		t.Fatal("提前取消失效")
	}
}

func TestSessionRejectsOldGenerationAndKeepsUnfinishedReceipts(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: st}
	account := &model.Account{UserID: "user", DriveID: "space", Token: &model.TokenInfo{AccessToken: "old"}}
	if err = st.SaveAccount(account); err != nil {
		t.Fatal(err)
	}
	old, err := st.GetAccount("user")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"completed", "unknown", "pending"} {
		if err = st.SaveShareImport(model.ShareImportReceipt{AccountID: "user", DriveID: "space", ID: status, Items: []model.ShareImportItem{{Status: status}}}); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := a.AccountRecordCounts("user")
	if err != nil || counts.Pending != 2 || counts.Finished != 1 {
		t.Fatal(counts, err)
	}
	if err = a.RemoveAccount("user"); err != nil {
		t.Fatal(err)
	}
	account.Token.AccessToken = "fresh"
	if err = st.SaveAccount(account); err != nil {
		t.Fatal(err)
	}
	if _, err = st.UpdateAccountSession("user", old.Token.LoginGeneration, func(current *model.Account) { current.Token = old.Token }); err == nil {
		t.Fatal("旧的登录代次仍允许回写")
	}
	current, err := st.GetAccount("user")
	if err != nil || current.Token.AccessToken != "fresh" {
		t.Fatal("新凭据被覆盖", err)
	}
	counts, err = a.AccountRecordCounts("user")
	if err != nil || counts.Pending != 2 || counts.Finished != 0 {
		t.Fatal(counts, err)
	}
}
func TestSyncMissingAndBrokenConfig(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: st}
	if list, err := a.ListSyncConfigs(); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if err = a.SaveSyncConfig(sync.Config{ID: "manual", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if list, err := a.ListSyncConfigs(); err != nil || len(list) != 1 || list[0].Enabled {
		t.Fatal(list, err)
	}
	if err := os.WriteFile(filepath.Join(root, "sync.json"), []byte("["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ListSyncConfigs(); err == nil {
		t.Fatal("损坏的任务列表未报告错误")
	}
}

func TestAccountDisplayKeepsCredentialsInStore(t *testing.T) {
	acc := &model.Account{Token: &model.TokenInfo{UserName: "name", AccessToken: "access", RefreshToken: "refresh", OpenAPIAccessToken: "open", Conn: &model.ConnConfig{Password: "password", SessionToken: "session"}}}
	display := accountForDisplay(acc)
	if display.Token.AccessToken != "" || display.Token.RefreshToken != "" || display.Token.OpenAPIAccessToken != "" || display.Token.Conn.Password != "" || display.Token.Conn.SessionToken != "" {
		t.Fatal("显示资料含登录凭据")
	}
	if display.Token.UserName != "name" || acc.Token.AccessToken != "access" || acc.Token.Conn.Password != "password" {
		t.Fatal("展示副本影响了账号资料")
	}
}
