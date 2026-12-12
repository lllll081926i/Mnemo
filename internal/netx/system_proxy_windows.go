//go:build windows

package netx

import (
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

const (
	internetSettingsRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	systemProxyCacheTTL          = 3 * time.Second
)

var (
	sysProxyMu    sync.Mutex
	sysProxyVal   string
	sysProxyUntil time.Time
)

// systemProxyURL reads the active per-user manual proxy with a short in-process
// TTL cache so high-frequency HTTP requests avoid repeated registry opens.
// PAC/WPAD settings do not expose a static proxy URL and are deliberately not guessed.
func systemProxyURL() string {
	now := time.Now()
	sysProxyMu.Lock()
	if now.Before(sysProxyUntil) {
		val := sysProxyVal
		sysProxyMu.Unlock()
		return val
	}
	sysProxyMu.Unlock()

	val := readSystemProxyURL()

	sysProxyMu.Lock()
	sysProxyVal = val
	sysProxyUntil = time.Now().Add(systemProxyCacheTTL)
	sysProxyMu.Unlock()
	return val
}

func readSystemProxyURL() string {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return ""
	}
	raw, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return normalizeSystemProxy(raw)
}
