package app

import (
	"testing"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
	"mnemo-go/internal/store"
)

func TestExpiredCredentialsPreserveAccountAndIdentity(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original := &model.Account{
		UserID: "pikpak_account", DriveID: "pikpak_account",
		CustomName: "我的账号", CustomIcon: "icon.svg", Order: 7,
		Token: &model.TokenInfo{TokenFrom: "pikpak", AccessToken: "expired"},
	}
	if err := st.SaveAccount(original); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.store = st
	a.handleDriveOperationError(original.UserID, original.DriveID, drive.ErrUnauthorized)
	current, err := st.GetAccount(original.UserID)
	if err != nil || current == nil {
		t.Fatalf("expired account should remain in store: %v", err)
	}
	if current.AuthState != "reauth_required" || current.CustomName != original.CustomName ||
		current.CustomIcon != original.CustomIcon || current.Order != original.Order ||
		current.DriveID != original.DriveID {
		t.Fatalf("expired account identity changed: %+v", current)
	}
	if current.Token == nil || current.Token.AccessToken != "expired" {
		t.Fatalf("existing credentials lost before reauthorization: %+v", current.Token)
	}
	a.handleDriveOperationError(original.UserID, original.DriveID, drive.ErrUnauthorized)
	after, err := st.GetAccount(original.UserID)
	if err != nil || after == nil || after.AuthState != "reauth_required" {
		t.Fatalf("repeated expiration destroyed account: %+v %v", after, err)
	}
}

func TestReauthorizationUpdatesOnlyExistingAccountAndSpace(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original := &model.Account{UserID: "pikpak_original", DriveID: "original-drive", CustomName: "原账号", CustomIcon: "icon.svg", Order: 7, AuthState: "reauth_required", Token: &model.TokenInfo{TokenFrom: "pikpak", AccessToken: "old"}}
	if err := state.SaveAccount(original); err != nil {
		t.Fatal(err)
	}
	token := &model.TokenInfo{TokenFrom: "pikpak", AccessToken: "new"}
	if _, err := state.ReauthorizeAccount(original.UserID, "wrong-drive", token); err == nil {
		t.Fatal("接受了不同网盘空间")
	}
	if _, err := state.ReauthorizeAccount("pikpak_missing", original.DriveID, token); err == nil {
		t.Fatal("重新授权创建了新账号")
	}
	unchanged, err := state.GetAccount(original.UserID)
	if err != nil || unchanged.AuthState != "reauth_required" || unchanged.Token.AccessToken != "old" {
		t.Fatalf("失败的授权修改了原账号: %v", err)
	}
	updated, err := state.ReauthorizeAccount(original.UserID, original.DriveID, token)
	if err != nil || updated.AuthState != "" || updated.Token.AccessToken != "new" || updated.CustomName != original.CustomName || updated.CustomIcon != original.CustomIcon || updated.Order != original.Order || updated.DriveID != original.DriveID {
		t.Fatalf("重新授权未保留原账号: %v", err)
	}
}

func TestFinishReauthorizationMarksRefreshCached(t *testing.T) {
	a := NewApp()
	acc := &model.Account{
		UserID:  "pikpak_reauth_cached",
		DriveID: "pikpak:reauth_cached",
		Token:   &model.TokenInfo{TokenFrom: "pikpak", AccessToken: "fresh"},
	}
	a.finishReauthorization(acc)
	if !a.accountRefreshCached(acc.UserID) {
		t.Fatal("finishReauthorization should mark account refresh cached to avoid immediate redundant token refresh")
	}
}

func TestPikPakDailyDownloadQuotaTrackingAndReset(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	freeAcc := &model.Account{
		UserID:  "pikpak_free_quota",
		DriveID: "pikpak:free_quota",
		Token: &model.TokenInfo{
			TokenFrom:         model.ProviderPikpak,
			TotalSize:         6 << 30,
			UsedSize:          0,
			DailyDownloadDate: "2000-01-01",
			DailyDownloadUsed: 5 << 30,
		},
	}
	vipAcc := &model.Account{
		UserID:  "pikpak_vip_quota",
		DriveID: "pikpak:vip_quota",
		Token: &model.TokenInfo{
			TokenFrom: model.ProviderPikpak,
			TotalSize: 10 << 40,
			VIPName:   "Platinum VIP",
		},
	}
	if err := st.SaveAccount(freeAcc); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccount(vipAcc); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.store = st

	// 跨日后免费账号当日已用应自动归零，且空盘 0 字节不误算为 100% 满。
	syncAccountUsage(freeAcc)
	if freeAcc.Usage == nil || freeAcc.Usage.Used != 0 || freeAcc.Usage.Size != 6<<30 {
		t.Fatalf("empty disk usage corrupted: %+v", freeAcc.Usage)
	}
	if freeAcc.DownloadQuota == nil || freeAcc.DownloadQuota.Used != 0 || freeAcc.DownloadQuota.Size != 20<<30 {
		t.Fatalf("unexpected initial daily quota: %+v", freeAcc.DownloadQuota)
	}

	// 记录下载增量 3 GiB，并校验持久化累加。
	a.recordAccountDownloadBytes(freeAcc.UserID, 3<<30, false)
	got, err := st.GetAccount(freeAcc.UserID)
	if err != nil || got.DownloadQuota == nil || got.DownloadQuota.Used != 3<<30 {
		t.Fatalf("after 3GiB download: %+v, err=%v", got.DownloadQuota, err)
	}

	// 触发限额命中后直接封顶至 20 GiB，且本月用量应同步累计为 3 GiB。
	a.recordAccountDownloadBytes(freeAcc.UserID, 0, true)
	got, err = st.GetAccount(freeAcc.UserID)
	if err != nil || got.DownloadQuota == nil || got.DownloadQuota.Used != 20<<30 {
		t.Fatalf("after limit hit: %+v, err=%v", got.DownloadQuota, err)
	}
	if got.MonthlyDownloadQuota == nil || got.MonthlyDownloadQuota.Size != 4<<40 || got.MonthlyDownloadQuota.Used != 3<<30 {
		t.Fatalf("unexpected free monthly download quota: %+v", got.MonthlyDownloadQuota)
	}

	// VIP 账号不受免费 20 GiB 日限额约束，但仍具备 4 TiB/月基础下行限额。
	syncAccountUsage(vipAcc)
	if vipAcc.DownloadQuota != nil {
		t.Fatalf("VIP account should not have free daily download quota: %+v", vipAcc.DownloadQuota)
	}
	if vipAcc.MonthlyDownloadQuota == nil || vipAcc.MonthlyDownloadQuota.Size != 4<<40 || vipAcc.MonthlyDownloadQuota.Used != 0 {
		t.Fatalf("VIP account should have 4 TiB monthly download quota: %+v", vipAcc.MonthlyDownloadQuota)
	}
	a.recordAccountDownloadBytes(vipAcc.UserID, 5<<30, false)
	gotVip, err := st.GetAccount(vipAcc.UserID)
	if err != nil || gotVip.MonthlyDownloadQuota == nil || gotVip.MonthlyDownloadQuota.Used != 5<<30 {
		t.Fatalf("VIP monthly quota tracking failed: %+v err=%v", gotVip.MonthlyDownloadQuota, err)
	}
}
