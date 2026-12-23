package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mnemo-go/internal/model"
	"mnemo-go/internal/vault"
)

// 密文只在账号文件中序列化，界面和账号事件只取得是否已保存。
type storedAccount struct {
	*model.Account
	LoginBox string `json:"login_box,omitempty"`
}

func decodeAccounts(raw []byte) ([]*model.Account, error) {
	var entries []*storedAccount
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	list := make([]*model.Account, 0, len(entries))
	for _, entry := range entries {
		if entry == nil || entry.Account == nil {
			continue
		}
		entry.Account.LoginBox = entry.LoginBox
		list = append(list, entry.Account)
	}
	return list, nil
}

type loginData struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func loginIdentity(a *model.Account) []byte {
	data, _ := json.Marshal([]string{"mnemo-login-v1", a.Provider(), a.UserID, a.DriveID})
	return data
}

// 部分旧驱动把密码放在 JSON 会话顶层。只处理该字段，保留令牌、设备和网盘设置。
func sessionFields(t *model.TokenInfo) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if t == nil || !strings.HasPrefix(strings.TrimSpace(t.RefreshToken), "{") || json.Unmarshal([]byte(t.RefreshToken), &fields) != nil {
		return nil
	}
	return fields
}

func HasSessionPassword(t *model.TokenInfo) bool {
	var password string
	return json.Unmarshal(sessionFields(t)["password"], &password) == nil && password != ""
}

func removeSessionPassword(t *model.TokenInfo) {
	fields := sessionFields(t)
	if _, ok := fields["password"]; !ok {
		return
	}
	delete(fields, "password")
	raw, _ := json.Marshal(fields)
	t.RefreshToken = string(raw)
}

func (s *Store) loginDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return filepath.Dir(s.path(accountsFile))
}

// PrepareLoginPassword 仅在服务商成功确认账号身份后调用。
func (s *Store) PrepareLoginPassword(a *model.Account, username, password string, remember bool) error {
	a.LoginBox = ""
	removeSessionPassword(a.Token)
	if !remember {
		return nil
	}
	if username == "" || password == "" || a.UserID == "" || a.DriveID == "" {
		return errors.New("保存密码需要已确认的原账号和空间")
	}
	data, err := json.Marshal(loginData{username, password})
	if err != nil {
		return err
	}
	defer clear(data)
	list, err := s.readAccounts()
	if err != nil {
		return err
	}
	create := true
	for _, current := range list {
		if current.LoginBox != "" {
			create = false
			break
		}
	}
	dir := s.loginDir()
	sealed, err := vault.SealLogin(dir, loginIdentity(a), data, create)
	if err != nil {
		return errors.New("系统密钥库不可用，未保存密码。请解锁系统密钥库或取消勾选后登录")
	}
	verified, err := vault.OpenLogin(dir, loginIdentity(a), sealed)
	defer clear(verified)
	if err != nil || !bytes.Equal(verified, data) {
		return errors.New("保存密码后核对失败，未更新原账号")
	}
	a.LoginBox = sealed
	return nil
}

func (s *Store) openPassword(a *model.Account) (loginData, error) {
	var data loginData
	plain, err := vault.OpenLogin(s.loginDir(), loginIdentity(a), a.LoginBox)
	defer clear(plain)
	if err != nil || json.Unmarshal(plain, &data) != nil || data.Username == "" || data.Password == "" {
		return loginData{}, errors.New("无法读取已保存的密码，请切换为手动输入")
	}
	return data, nil
}

func (s *Store) LoginForAccount(provider, user string) (string, string, uint64, error) {
	a, err := s.GetAccount(user)
	if err != nil || a.Token == nil || a.Provider() != provider || a.LoginBox == "" {
		return "", "", 0, errors.New("当前网盘账号没有可用的已保存密码")
	}
	data, err := s.openPassword(a)
	if err != nil {
		return "", "", 0, err
	}
	return data.Username, data.Password, a.Token.LoginGeneration, nil
}

// 驱动仅在会话失效后请求密码。旧请求不得读取新登录保存的密码。
func (s *Store) PasswordForDrive(tok *model.TokenInfo, username string) string {
	if tok == nil || tok.UserID == "" || username == "" {
		return ""
	}
	a, err := s.GetAccount(tok.UserID)
	if err != nil || a.Token == nil || a.LoginBox == "" || a.Provider() != tok.TokenFrom ||
		a.DriveID != tok.DefaultDriveID || a.Token.LoginGeneration != tok.LoginGeneration {
		return ""
	}
	data, err := s.openPassword(a)
	if err != nil || data.Username != username {
		return ""
	}
	return data.Password
}

func (s *Store) ForgetLoginPassword(user string) (*model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.UserID != user {
			continue
		}
		a.LoginBox = ""
		removeSessionPassword(a.Token)
		if err := s.writeAccountsUnlocked(list); err != nil {
			return nil, err
		}
		s.advanceLogin(user)
		return a, nil
	}
	return nil, os.ErrNotExist
}
