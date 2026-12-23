package vault

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoginCipherRequiresProtectedKey(t *testing.T) {
	dir := t.TempDir()
	missing := errors.New("系统密钥库锁定")
	withProtectedKeyAdapter(t, func(string) ([]byte, error) { return nil, os.ErrNotExist }, func(string, []byte) error { return missing })
	if box, err := SealLogin(dir, []byte("a"), []byte("test"), true); !errors.Is(err, missing) || box != "" {
		t.Fatal("密钥库不可用时未拒绝保存")
	}
	if _, err := os.Stat(filepath.Join(dir, "login-v1", keyfile)); !os.IsNotExist(err) {
		t.Fatal("创建了不受保护的密钥")
	}
}
func TestLoginKeyReadback(t *testing.T) {
	var key []byte
	withProtectedKeyAdapter(t, func(string) ([]byte, error) {
		if key == nil {
			return nil, os.ErrNotExist
		}
		return bytes.Clone(key), nil
	}, func(_ string, k []byte) error { key = bytes.Clone(k); key[0] ^= 1; return nil })
	if _, err := SealLogin(t.TempDir(), nil, []byte("test"), true); err == nil {
		t.Fatal("未发现密钥回读不一致")
	}
}
func TestLoginBoxIdentityAndIntegrity(t *testing.T) {
	dir := t.TempDir()
	var key []byte
	withProtectedKeyAdapter(t, func(string) ([]byte, error) {
		if key == nil {
			return nil, os.ErrNotExist
		}
		return bytes.Clone(key), nil
	}, func(_ string, k []byte) error { key = bytes.Clone(k); return nil })
	id, plain := []byte("account-a"), []byte("sample")
	box, err := SealLogin(dir, id, plain, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SealLogin(dir, id, plain, false)
	if err != nil || second == box {
		t.Fatal("重复加密未使用随机数")
	}
	if got, err := OpenLogin(dir, id, box); err != nil || !bytes.Equal(got, plain) {
		t.Fatal("无法还原原始数据")
	}
	if _, err := OpenLogin(dir, []byte("account-b"), box); err == nil {
		t.Fatal("跨账号解密成功")
	}
	raw, _ := base64.StdEncoding.DecodeString(box)
	raw[len(raw)-1] ^= 1
	if _, err := OpenLogin(dir, id, base64.StdEncoding.EncodeToString(raw)); err == nil {
		t.Fatal("未拒绝修改后的密文")
	}
	key = nil
	if _, err := SealLogin(dir, id, plain, false); err == nil || key != nil {
		t.Fatal("原密钥丢失后擅自创建新密钥")
	}
}
