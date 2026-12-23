package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// 记住密码使用独立的系统密钥。禁止复用旧版明文密钥文件。
var loginKeyMu sync.Mutex

func loginCipher(dir string, create bool) (cipher.AEAD, error) {
	loginKeyMu.Lock()
	defer loginKeyMu.Unlock()
	home := filepath.Join(dir, "login-v1")
	if create {
		if err := os.MkdirAll(home, 0700); err != nil {
			return nil, err
		}
	}
	key, err := readProtectedKey(home)
	if create && errors.Is(err, os.ErrNotExist) {
		fresh := make([]byte, 32)
		defer clear(fresh)
		rand.Read(fresh)
		if err = writeProtectedKey(home, fresh); err != nil {
			return nil, err
		}
		key, err = readProtectedKey(home)
		if err == nil && !bytes.Equal(key, fresh) {
			clear(key)
			return nil, errors.New("系统密钥写入后未通过核对")
		}
	}
	if err != nil {
		return nil, err
	}
	defer clear(key)
	if len(key) != 32 {
		return nil, errors.New("系统登录密钥格式错误")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func SealLogin(dir string, identity, plain []byte, create bool) (string, error) {
	aead, err := loginCipher(dir, create)
	if err != nil {
		return "", err
	}
	raw := aead.Seal(nil, nil, plain, identity)
	return base64.StdEncoding.EncodeToString(raw), nil
}

func OpenLogin(dir string, identity []byte, encoded string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	aead, err := loginCipher(dir, false)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nil, raw, identity)
}
