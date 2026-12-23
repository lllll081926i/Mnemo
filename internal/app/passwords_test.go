package app

import (
	"mnemo-go/internal/model"
	"testing"
)

func TestPasswordLoginSelection(t *testing.T) {
	supported := map[string]bool{"pan123": true, "pan139": true, "pan189": true, "lanzou": true, "ilanzou": true, "pikpak": true, "thunder": true}
	for _, id := range model.AllProviders() {
		if allowsPasswordLogin(id) != supported[id] {
			t.Errorf("密码登录能力不符 %s", id)
		}
	}
	application := &App{}
	for _, tc := range []struct {
		provider, user string
		config         map[string]string
	}{
		{"pan139", "", map[string]string{"login_mode": "sms", "remember_password": "true", "sms_code": "123456"}},
		{"onedrive", "", map[string]string{"remember_password": "true"}},
		{"lanzou", "", map[string]string{"cookie": "test", "remember_password": "true"}},
		{"pan123", "", map[string]string{"use_saved_password": "true"}},
		{"pan123", "pan123_a", map[string]string{"username": "another", "use_saved_password": "true"}},
		{"thunder", "thunder_a", map[string]string{"refresh_token": "test", "use_saved_password": "true"}},
		{"pan139", "pan139_a", map[string]string{"authorization": "test", "use_saved_password": "true"}},
	} {
		if _, err := application.preparePasswordLogin(tc.provider, tc.user, tc.config); err == nil {
			t.Errorf("未拒绝 %s 的无效密码请求", tc.provider)
		}
	}
}
