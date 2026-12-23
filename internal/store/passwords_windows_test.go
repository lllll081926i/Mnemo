package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"mnemo-go/internal/model"
	"mnemo-go/internal/vault"
)

func TestSavedPasswordDPAPI(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const user = "pan123_42"
	const space = "pan123:42"
	const password = " sample-only-pass "
	token := &model.TokenInfo{TokenFrom: "pan123", UserID: user, DefaultDriveID: space, AccessToken: "session", RefreshToken: `{"username":"test","password":" sample-only-pass ","setting":1}`}
	a := &model.Account{UserID: user, DriveID: space, Token: token}
	if err := st.PrepareLoginPassword(a, "test", password, true); err != nil {
		t.Fatal(err)
	}
	if a.LoginBox == "" || HasSessionPassword(a.Token) {
		t.Fatal("账号密码未分离")
	}
	if err := st.SaveAccount(a); err != nil {
		t.Fatal(err)
	}
	verify := func() {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, accountsFile))
		if err != nil {
			t.Fatal(err)
		}
		plain, err := vault.Decrypt(string(raw), dir)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(password)) || bytes.Contains(plain, []byte(password)) || !bytes.Contains(plain, []byte("login_box")) {
			t.Fatal("密码未独立加密")
		}
	}
	verify()
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	name, pwd, generation, err := st.LoginForAccount("pan123", user)
	if err != nil || name != "test" || pwd != password {
		t.Fatal("重启后无法读取完整密码")
	}
	if _, _, _, err := st.LoginForAccount("other", user); err == nil {
		t.Fatal("错误的网盘可取用密码")
	}
	changed := *a
	changed.DriveID = "pan123:another"
	if _, err := st.openPassword(&changed); err == nil {
		t.Fatal("错误空间可读取密码")
	}
	current, err := st.GetAccount(user)
	if err != nil {
		t.Fatal(err)
	}
	if st.PasswordForDrive(current.Token, "test") != password || st.PasswordForDrive(current.Token, "other") != "" {
		t.Fatal("续期密码与账号不匹配")
	}
	if _, err := st.UpdateAccountSession(user, generation, func(acc *model.Account) {
		acc.Token.RefreshToken = `{"username":"test","password":" sample-only-pass ","setting":2}`
	}); err != nil {
		t.Fatal(err)
	}
	verify()
	if _, err := st.ForgetLoginPassword(user); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.LoginForAccount("pan123", user); err == nil || st.PasswordForDrive(current.Token, "test") != "" {
		t.Fatal("密码已忘记仍可读取")
	}
	if _, err := st.ReauthorizeLogin(user, space, token, &a.LoginBox, &generation); err == nil {
		t.Fatal("旧的登录结果重新写入了密码")
	}
	if err := st.DeleteAccount(user); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccount(current); err != nil {
		t.Fatal(err)
	}
	if st.PasswordForDrive(current.Token, "test") != "" {
		t.Fatal("删除后重加，旧会话仍可取用密码")
	}
	if _, err := st.ReauthorizeLogin(user, space, token, &a.LoginBox, &generation); err == nil {
		t.Fatal("重加账号接受了旧登录结果")
	}
}
