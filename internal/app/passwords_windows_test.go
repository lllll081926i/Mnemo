package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"mnemo-go/internal/store"
)

func TestPasswordLoginLifecycle(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	application := &App{store: st}
	old := netx.TestTransportHook
	t.Cleanup(func() { netx.TestTransportHook = old; drive.SetPasswordResolver(nil) })
	const password = "sample-password-only"
	logins := 0
	expired, wrongUser, echo := false, false, false
	netx.TestTransportHook = favoriteTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/api/user/sign_in":
			logins++
			var payload map[string]any
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || payload["passport"] != "123456" || payload["password"] != password {
				t.Fatal("密码登录参数错误")
			}
			body = `{"code":200,"data":{"token":"session-only"}}`
			if echo {
				body = `{"code":400,"message":"sample-password-only"}`
			}
		case "/b/api/user/info":
			body = `{"code":0,"data":{"Uid":42}}`
			if wrongUser {
				body = `{"code":0,"data":{"Uid":43}}`
			}
			if expired {
				expired = false
				body = `{"code":401}`
			}
		default:
			t.Fatalf("意外的登录路径 %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	config := map[string]string{"username": "123456", "password": password}
	account, err := application.ProviderLogin("pan123", config)
	if err != nil {
		t.Fatal(err)
	}
	if !account.PasswordLogin || account.HasSavedLogin || account.HasLegacyPassword {
		t.Fatal("默认保存了密码")
	}
	current, _ := st.GetAccount(account.UserID)
	if store.HasSessionPassword(current.Token) {
		t.Fatal("会话中保留了密码")
	}
	config["remember_password"] = "true"
	account, err = application.ProviderLogin("pan123", config)
	if err != nil {
		t.Fatal(err)
	}
	if !account.HasSavedLogin || account.LoginBox != "" {
		t.Fatal("账号展示状态错误")
	}
	encoded, _ := json.Marshal(application.ListAccounts())
	for _, part := range []string{password, "session-only", "login_box"} {
		if strings.Contains(string(encoded), part) {
			t.Fatal("向界面暴露了登录信息")
		}
	}
	st, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	application = &App{store: st}
	saved := map[string]string{"reauth_user_id": account.UserID, "use_saved_password": "true"}
	if _, err := application.ProviderLogin("pikpak", saved); err == nil {
		t.Fatal("网盘之间复用了密码")
	}
	if _, err := application.ProviderLogin("pan123", saved); err != nil {
		t.Fatal(err)
	}
	if logins != 3 || saved["password"] != "" || saved["username"] != "" {
		t.Fatal("重登时改写了调用方表单")
	}
	current, err = st.GetAccount(account.UserID)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	drive.SetPasswordResolver(func(tok *model.TokenInfo, name string) string { reads++; return st.PasswordForDrive(tok, name) })
	reg, ok := drive.Get("pan123")
	if !ok {
		t.Fatal("123 云盘未注册")
	}
	ctx := drive.Context{UserID: account.UserID, DriveID: account.DriveID, Token: current.Token}
	for _, fail := range []bool{false, true} {
		expired = fail
		if _, err := reg.Factory().RefreshAccount(context.Background(), ctx, current.Token); err != nil {
			t.Fatal(err)
		}
		if !fail && reads != 0 {
			t.Fatal("有效会话读取了密码")
		}
	}
	if logins != 4 || reads != 1 || store.HasSessionPassword(current.Token) {
		t.Fatal("过期会话未按需重登")
	}
	wrongUser = true
	if _, err := application.ProviderLogin("pan123", saved); err == nil || len(application.ListAccounts()) != 1 {
		t.Fatal("未拒绝其他账号")
	}
	wrongUser = false
	echo = true
	if _, err := application.ProviderLogin("pan123", saved); err == nil || strings.Contains(err.Error(), password) {
		t.Fatal("登录失败泄露密码")
	}
	if err := application.ForgetLoginPassword(account.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := application.ProviderLogin("pan123", saved); err == nil || logins != 6 {
		t.Fatal("仍可使用已忘记密码")
	}
	current, err = st.GetAccount(account.UserID)
	if err != nil || current.LoginBox != "" || current.Token.AccessToken != "session-only" {
		t.Fatal("忘记密码影响了授权会话")
	}
}
