package store

import (
	"mnemo-go/internal/model"
	"testing"
)

func TestLegacyPasswordRemoval(t *testing.T) {
	for _, forget := range []bool{false, true} {
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		a := &model.Account{UserID: "test", DriveID: "test:1", Token: &model.TokenInfo{AccessToken: "session", RefreshToken: `{"username":"test","password":"old","setting":42}`}}
		if !HasSessionPassword(a.Token) {
			t.Fatal("未识别旧版密码")
		}
		if !forget {
			if err := st.PrepareLoginPassword(a, "test", "old", false); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.SaveAccount(a); err != nil {
			t.Fatal(err)
		}
		if forget {
			if _, err := st.ForgetLoginPassword(a.UserID); err != nil {
				t.Fatal(err)
			}
		}
		after, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := after.GetAccount("test")
		if err != nil {
			t.Fatal(err)
		}
		if got.LoginBox != "" || sessionFields(got.Token)["password"] != nil || string(sessionFields(got.Token)["setting"]) != "42" || got.Token.AccessToken != "session" {
			t.Fatal("忘记密码未生效或影响了会话")
		}
	}
}
