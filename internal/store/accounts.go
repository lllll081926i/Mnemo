package store

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"mnemo-go/internal/model"
	"mnemo-go/internal/vault"
)

const accountsFile = "accounts.json"

// readAccounts reads the encrypted accounts file from the accounts dir.
func (s *Store) readAccounts() ([]*model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readAccountsUnlocked()
}

func cloneAccount(a *model.Account) *model.Account {
	if a == nil {
		return nil
	}
	cp := *a
	if a.Usage != nil {
		usage := *a.Usage
		cp.Usage = &usage
	}
	if a.Token != nil {
		tok := *a.Token
		if a.Token.Conn != nil {
			conn := *a.Token.Conn
			tok.Conn = &conn
		}
		cp.Token = &tok
	}
	return &cp
}

func cloneAccounts(list []*model.Account) []*model.Account {
	if list == nil {
		return nil
	}
	out := make([]*model.Account, len(list))
	for i, a := range list {
		out[i] = cloneAccount(a)
	}
	return out
}

func (s *Store) readAccountsUnlocked() ([]*model.Account, error) {
	p := s.path(accountsFile)
	info, statErr := os.Stat(p)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			s.accountsCached = true
			s.accountsCache = nil
			s.accountsMod = time.Time{}
			s.accountsSize = 0
			return nil, nil
		}
		return nil, statErr
	}
	if s.accountsCached && info.ModTime().Equal(s.accountsMod) && info.Size() == s.accountsSize {
		return cloneAccounts(s.accountsCache), nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(b) == 0 {
		s.accountsCached = true
		s.accountsCache = nil
		s.accountsMod = info.ModTime()
		s.accountsSize = info.Size()
		return nil, nil
	}
	vaultDir := s.accountsDir
	if vaultDir == "" {
		vaultDir = s.dir
	}
	// Try decrypt; if it fails (legacy plaintext), fall back to raw JSON.
	var list []*model.Account
	plain, derr := vault.Decrypt(string(b), vaultDir)
	if derr == nil {
		defer clear(plain)
		var err error
		list, err = decodeAccounts(plain)
		if err != nil {
			return nil, err
		}
		compacted := compactAccounts(list)
		s.accountsCache = cloneAccounts(compacted)
		s.accountsCached = true
		s.accountsMod = info.ModTime()
		s.accountsSize = info.Size()
		return compacted, nil
	}
	// legacy plaintext migration
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	compacted := compactAccounts(list)
	s.accountsCache = cloneAccounts(compacted)
	s.accountsCached = true
	s.accountsMod = info.ModTime()
	s.accountsSize = info.Size()
	return compacted, nil
}

// compactAccounts tolerates partially written or hand-edited legacy account
// files. A JSON null entry must not make the Wails account binding panic while
// sorting or looking up accounts.
func compactAccounts(list []*model.Account) []*model.Account {
	if len(list) == 0 {
		return list
	}
	out := make([]*model.Account, 0, len(list))
	for _, account := range list {
		if account != nil {
			out = append(out, account)
		}
	}
	return out
}

// writeAccounts encrypts and writes the accounts list.
func (s *Store) writeAccounts(list []*model.Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeAccountsUnlocked(list)
}

func (s *Store) writeAccountsUnlocked(list []*model.Account) error {
	list = cloneAccounts(list)
	entries := make([]*storedAccount, 0, len(list))
	for _, account := range list {
		if account == nil {
			continue
		}
		if account.LoginBox != "" {
			removeSessionPassword(account.Token)
		}
		entries = append(entries, &storedAccount{Account: account, LoginBox: account.LoginBox})
	}
	b, err := json.MarshalIndent(entries, "", "  ")
	defer clear(b)
	if err != nil {
		return err
	}
	vaultDir := s.accountsDir
	if vaultDir == "" {
		vaultDir = s.dir
	}
	enc, err := vault.Encrypt(b, vaultDir)
	if err != nil {
		return err
	}
	if err := durableWrite(s.path(accountsFile), []byte(enc)); err != nil {
		s.accountsCached = false
		return err
	}
	saved, err := os.ReadFile(s.path(accountsFile))
	if err != nil || string(saved) != enc {
		s.accountsCached = false
		return errInvalid("保存账号后核对失败，请检查本机账号目录")
	}
	if info, err := os.Stat(s.path(accountsFile)); err == nil {
		s.accountsCache = cloneAccounts(compactAccounts(list))
		s.accountsCached = true
		s.accountsMod = info.ModTime()
		s.accountsSize = info.Size()
	} else {
		s.accountsCached = false
	}
	return nil
}

// ListAccounts returns all persisted accounts sorted by order then user id.
func (s *Store) ListAccounts() ([]*model.Account, error) {
	list, err := s.readAccounts()
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Order != list[j].Order {
			return list[i].Order < list[j].Order
		}
		return list[i].UserID < list[j].UserID
	})
	return list, nil
}

// GetAccount returns one account by user id.
func (s *Store) GetAccount(userID string) (*model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.UserID == userID {
			if a.Token != nil {
				a.Token.LoginGeneration = s.loginGenerations[userID]
			}
			return a, nil
		}
	}
	return nil, os.ErrNotExist
}

// SaveAccount upserts an account.
func (s *Store) SaveAccount(account *model.Account) error {
	return s.saveAccount(account, false, false)
}

// SaveLogin 在同一次写入中保留显示设置，避免非密码登录恢复刚刚忘记的密码。
func (s *Store) SaveLogin(account *model.Account, keepPassword bool) error {
	return s.saveAccount(account, true, keepPassword)
}

func (s *Store) saveAccount(account *model.Account, login, keepPassword bool) error {
	if account == nil || account.UserID == "" {
		return errInvalid("account user_id is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return err
	}
	replaced := false
	for i, a := range list {
		if a.UserID == account.UserID {
			if login {
				account.Order, account.CustomName, account.CustomIcon = a.Order, a.CustomName, a.CustomIcon
				if keepPassword && account.DriveID == a.DriveID && account.Provider() == a.Provider() {
					account.LoginBox = a.LoginBox
				}
			}
			list[i] = account
			replaced = true
			break
		}
	}
	if !replaced {
		if account.Order == 0 {
			account.Order = int64(len(list)) + 1
		}
		list = append(list, account)
	}
	if err := s.writeAccountsUnlocked(list); err != nil {
		return err
	}
	s.advanceLogin(account.UserID)
	return nil
}

func (s *Store) advanceLogin(id string) {
	if s.loginGenerations == nil {
		s.loginGenerations = map[string]uint64{}
	}
	s.loginGenerations[id]++
}

// UpdateAccountSession 在同一把锁内核对登录代次并只更新当前账号的指定字段。
func (s *Store) UpdateAccountSession(userID string, generation uint64, update func(*model.Account)) (*model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loginGenerations[userID] != generation {
		return nil, errInvalid("账号已经重新登录，请重试")
	}
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.UserID != userID || a.Token == nil {
			continue
		}
		a.Token.LoginGeneration = generation
		update(a)
		if err := s.writeAccountsUnlocked(list); err != nil {
			return nil, err
		}
		return a, nil
	}
	return nil, os.ErrNotExist
}

// DeleteAccount removes an account by user id.
func (s *Store) DeleteAccount(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return err
	}
	out := list[:0]
	for _, a := range list {
		if a.UserID != userID {
			out = append(out, a)
		}
	}
	return s.writeAccountsUnlocked(out)
}

func (s *Store) ReauthorizeAccount(userID, driveID string, token *model.TokenInfo) (*model.Account, error) {
	return s.ReauthorizeLogin(userID, driveID, token, nil, nil)
}

func (s *Store) ReauthorizeLogin(userID, driveID string, token *model.TokenInfo, box *string, generation *uint64) (*model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, account := range list {
		if account.UserID != userID {
			continue
		}
		if generation != nil && s.loginGenerations[userID] != *generation {
			return nil, errInvalid("原账号登录信息已变化，请重新操作")
		}
		if account.DriveID != driveID {
			return nil, errInvalid("授权返回的网盘空间与原账号不一致")
		}
		if box != nil {
			account.LoginBox = *box
		}
		account.Token = token
		account.AuthState = ""
		if err := s.writeAccountsUnlocked(list); err != nil {
			return nil, err
		}
		s.advanceLogin(userID)
		return account, nil
	}
	return nil, os.ErrNotExist
}

// UpdateAccountToken refreshes the token of an account.
func (s *Store) UpdateAccountToken(userID string, token *model.TokenInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.UserID == userID {
			a.Token = token
			return s.writeAccountsUnlocked(list)
		}
	}
	return os.ErrNotExist
}

// RenameMountedAccount updates only the display name of a WebDAV/S3 account.
// The account and drive ids, endpoint and credentials remain unchanged, so a
// rename never invalidates cached tasks or references held by the UI.
func (s *Store) RenameMountedAccount(userID, name string) (*model.Account, error) {
	userID = strings.TrimSpace(userID)
	name = strings.TrimSpace(name)
	if userID == "" || name == "" {
		return nil, fmt.Errorf("mounted account name is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, account := range list {
		if account == nil || account.UserID != userID {
			continue
		}
		provider := account.Provider()
		if provider != model.ProviderWebdav && provider != model.ProviderS3 {
			return nil, fmt.Errorf("仅支持重命名 WebDAV/S3 挂载账号")
		}
		if account.Token == nil || account.Token.Conn == nil {
			return nil, fmt.Errorf("挂载账号连接配置不存在")
		}
		account.Token.UserName = name
		account.Token.Name = name
		account.Token.NickName = name
		account.Token.Conn.Name = name
		if err := s.writeAccountsUnlocked(list); err != nil {
			return nil, err
		}
		return account, nil
	}
	return nil, os.ErrNotExist
}

// UpdateAccountCustomMeta sets user-defined custom name and custom icon for any account.
func (s *Store) UpdateAccountCustomMeta(userID, customName, customIcon string) (*model.Account, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("user ID is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsUnlocked()
	if err != nil {
		return nil, err
	}
	for _, account := range list {
		if account == nil || account.UserID != userID {
			continue
		}
		account.CustomName = strings.TrimSpace(customName)
		account.CustomIcon = strings.TrimSpace(customIcon)
		if err := s.writeAccountsUnlocked(list); err != nil {
			return nil, err
		}
		return account, nil
	}
	return nil, os.ErrNotExist
}
