package app

import (
	"errors"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/store"
)

func allowsPasswordLogin(provider string) bool {
	reg, ok := drive.Get(provider)
	if !ok || reg.Auth == nil {
		return false
	}
	username, password := false, false
	for _, field := range reg.Login.Fields {
		if field.Key == "username" && field.Purpose == "account" {
			username = true
		}
		if field.Key == "password" && field.Purpose == "password" && field.Type == "password" {
			password = true
		}
	}
	return username && password
}

type passwordRequest struct {
	active, remember bool
	generation       *uint64
}

func (a *App) preparePasswordLogin(provider, user string, config map[string]string) (passwordRequest, error) {
	var choice passwordRequest
	saved := config["use_saved_password"] == "true"
	remember := config["remember_password"] == "true"
	delete(config, "use_saved_password")
	delete(config, "remember_password")
	mode := strings.ToLower(strings.TrimSpace(config["login_mode"]))
	eligible := allowsPasswordLogin(provider) && (mode == "" || mode == "password")
	for _, key := range []string{"sms_code", "cookie", "authorization", "refresh_token", "mail_cookies"} {
		if strings.TrimSpace(config[key]) != "" {
			eligible = false
		}
	}
	if !eligible && (saved || remember) {
		return choice, errors.New("仅支持账号密码登录时使用本机密码")
	}
	if !eligible {
		return choice, nil
	}
	if saved {
		if user == "" || config["username"] != "" || config["password"] != "" {
			return choice, errors.New("只能为原账号使用已保存的密码")
		}
		st, err := a.storeOrError()
		if err != nil {
			return choice, err
		}
		name, password, generation, err := st.LoginForAccount(provider, user)
		if err != nil {
			return choice, err
		}
		config["username"], config["password"] = name, password
		choice.generation = &generation
	}
	choice.active = strings.TrimSpace(config["username"]) != "" && config["password"] != ""
	choice.remember = saved || remember
	if choice.remember && !choice.active {
		return choice, errors.New("保存密码需要完整的账号和密码")
	}
	return choice, nil
}

func (a *App) ForgetLoginPassword(user string) error {
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	account, err := st.GetAccount(user)
	if err != nil {
		return err
	}
	if !allowsPasswordLogin(account.Provider()) {
		return errors.New("此网盘没有可移除的登录密码")
	}
	updated, err := st.ForgetLoginPassword(user)
	if err != nil {
		return err
	}
	a.emit("account:changed", updated)
	return nil
}

func displayPasswordState(out, account *model.Account) {
	out.LoginBox = ""
	out.PasswordLogin = allowsPasswordLogin(account.Provider())
	out.HasSavedLogin = out.PasswordLogin && account.LoginBox != ""
	out.HasLegacyPassword = out.PasswordLogin && !out.HasSavedLogin && store.HasSessionPassword(account.Token)
}
