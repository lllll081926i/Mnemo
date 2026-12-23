package registrycheck

import (
	"testing"

	"mnemo-go/internal/drive"
	_ "mnemo-go/internal/drive/providers"
	"mnemo-go/internal/model"
)

func TestAllProvidersRegistered(t *testing.T) {
	want := []string{"aliopen", "dropbox", "gdrive", "guangya", "ilanzou", "lanzou", "onedrive", "pan123", "pan139", "pan189", "pikpak", "s3", "thunder", "webdav"}
	if drive.Count() != len(want) {
		t.Fatalf("registered %d providers, want %d", drive.Count(), len(want))
	}
	seen := map[string]bool{}
	for _, p := range drive.All() {
		seen[p.ID] = true
		if p.Caps.Provider != p.ID {
			t.Errorf("caps provider mismatch for %s", p.ID)
		}
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("provider %s not registered", w)
		}
	}
	// 已移除的网盘不能继续注册。
	if seen["gofile"] || seen["yike"] {
		t.Error("已移除的网盘仍被注册")
	}
	_ = model.ProviderUnknown
}

func TestShareCapabilitiesMatchImplementedAdapters(t *testing.T) {
	creation := map[string]bool{"ilanzou": true, "pikpak": true, "aliopen": true, "pan123": true, "pan139": true, "pan189": true, "guangya": true, "onedrive": true, "dropbox": true, "lanzou": true, "s3": true, "thunder": true}
	for _, registration := range drive.All() {
		adapter := registration.Factory()
		_, imports := adapter.(drive.ShareImportDriver)
		_, cancels := adapter.(drive.ShareCancellationDriver)
		for _, caps := range []drive.Capabilities{registration.Caps, adapter.Capabilities(), drive.RegistryCaps(registration.ID)} {
			if caps.CreateShare != creation[registration.ID] || caps.ImportShare != imports || caps.CancelCreatedShares != cancels {
				t.Errorf("%s 分享能力与实现不符: %+v", registration.ID, caps)
			}
		}
		if _, streams := adapter.(drive.StreamUploader); streams {
			t.Errorf("%s 已新增流上传实现，应补充真实目标 ID 契约后重新审计迁移", registration.ID)
		}
	}
}

func TestColdFreshLookupsCannotReturnPlaceholderMetadata(testContext *testing.T) {
	for _, provider := range []string{"lanzou", "ilanzou", "pan189"} {
		testContext.Run(provider, func(testContext *testing.T) {
			fresh, ok := drive.New(provider).(drive.FreshFileDriver)
			if !ok {
				testContext.Fatal("缺少冷启动校验保护")
			}
			file, err := fresh.GetFileFresh(testContext.Context(), drive.Context{}, "uncached-file")
			if err == nil || file != nil {
				testContext.Fatalf("占位大小 0 不能作为真实文件证据: %+v, %v", file, err)
			}
		})
	}
}

func TestFavoriteCapabilitiesMatchCompleteNativeAdapters(t *testing.T) {
	native := map[string]bool{"pikpak": true, "onedrive": true, "pan123": true, "aliopen": true, "gdrive": true}
	for _, p := range drive.All() {
		_, implemented := p.Factory().(drive.RemoteFavorites)
		if implemented != native[p.ID] || p.Caps.Favorite != native[p.ID] {
			t.Errorf("%s favorite capability=%v adapter=%v", p.ID, p.Caps.Favorite, implemented)
		}
	}
}

func TestOfflineCapabilitiesMatchCompleteAdapters(testContext *testing.T) {
	for _, registration := range drive.All() {
		testContext.Run(registration.ID, func(testContext *testing.T) {
			adapter := registration.Factory()
			_, implemented := adapter.(drive.OfflineDriver)
			if registration.Caps.OfflineDownload != implemented {
				testContext.Errorf("云离线注册开关=%v，完整实现=%v", registration.Caps.OfflineDownload, implemented)
			}
			if adapter.Capabilities().OfflineDownload != implemented {
				testContext.Errorf("驱动的云离线开关与完整实现不一致")
			}
			if drive.RegistryCaps(registration.ID).OfflineDownload != implemented {
				testContext.Errorf("门面的云离线开关与完整实现不一致")
			}
		})
	}
}

func TestFileCapabilityAdapters(t *testing.T) {
	for _, p := range drive.All() {
		d := p.Factory()
		if _, ok := d.(drive.CloudDeletionChecker); ok != (p.ID == "onedrive") {
			t.Errorf("%s 云端删除核对能力登记错误", p.ID)
		}
		_, managed := d.(drive.ManagedTrashDriver)
		_, changes := d.(drive.ChangeDriver)
		_, version := d.(drive.VersionDriver)
		_, export := d.(drive.ExportDriver)
		_, receipt := d.(drive.CopyReceiptDriver)
		if receipt != (p.ID == "dropbox" || p.ID == "gdrive" || p.ID == "pan123") {
			t.Errorf("%s 复制回执适配器登记错误", p.ID)
		}
		_, thumbnail := d.(drive.ThumbnailDriver)
		if thumbnail != (p.ID == "dropbox") {
			t.Errorf("%s 缩略图适配器登记错误", p.ID)
		}
		for _, caps := range []drive.Capabilities{p.Caps, d.Capabilities(), drive.RegistryCaps(p.ID)} {
			if caps.ManagedTrash != managed || managed && !caps.LocalDeletionHistory {
				t.Errorf("%s 应用回收站能力与适配器不一致", p.ID)
			}
			if caps.ChangeNotice != changes || caps.Versions != version || caps.Export != export {
				t.Errorf("%s 版本历史或导出能力不匹配", p.ID)
			}
		}
	}
}
