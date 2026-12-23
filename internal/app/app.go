// Package app is the Wails binding layer. All methods on App are callable from
// the frontend; state changes are pushed via Events.Emit.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sync/singleflight"

	"mnemo-go/internal/captcha"
	"mnemo-go/internal/config"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	_ "mnemo-go/internal/drive/providers" // register all plugins
	"mnemo-go/internal/drive/providers/pan139"
	"mnemo-go/internal/drive/providers/pan189"
	"mnemo-go/internal/drive/providers/pikpak"
	"mnemo-go/internal/drive/providers/thunder"
	"mnemo-go/internal/logging"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
	"mnemo-go/internal/preview"
	"mnemo-go/internal/store"
	"mnemo-go/internal/transfer"
	"mnemo-go/internal/transfer/dlengine"
	"mnemo-go/internal/transfer/migrate"
	"mnemo-go/internal/updater"
	"os"
	"strings"
	"time"
)

// App is the root Wails-bound struct.
type App struct {
	diagnosticsMu   sync.Mutex
	diagnostics     *DiagnosticReport
	previewWindows  sync.Map
	previewStopping atomic.Bool
	stateMu         sync.RWMutex
	persistMu       sync.Mutex
	persistErr      error
	ctx             context.Context
	store           *store.Store
	preview         *preview.Server
	imageCache      *preview.ImageCache
	dl              *transfer.Manager
	uploads         *transfer.UploadQueue
	secrets         config.Secrets
	dataDir         string

	updateMu       sync.Mutex
	updateCheckMu  sync.Mutex
	updateInfo     *updater.Info
	updateRun      *updateDownloadRun
	updateReady    *verifiedUpdate
	updateState    UpdateStatus
	updateApplying bool

	migrate         *migrate.Engine
	scheduler       *syncEngineState
	schedStop       chan struct{} // 同步调度器停止信号，由 Shutdown 关闭
	keepAliveCancel context.CancelFunc
	shutdownOnce    sync.Once
	forceQuit       atomic.Bool
	quitMu          sync.Mutex
	quitPending     bool
	quitConfirmed   bool

	changeFeeds              sync.Map
	loginMu                  sync.Mutex
	loginAttempts            map[string]context.CancelFunc
	accountRefreshMu         sync.Mutex
	accountRefreshLast       map[string]time.Time
	accountRefreshRetryAfter map[string]time.Time
	accountRefreshGroup      singleflight.Group
	expiredAccounts          sync.Map // user id -> struct{}; deduplicates removal/events from concurrent provider calls
	favoriteLocks            sync.Map // account/drive -> *sync.Mutex; serializes cloud snapshots and edits

	syncRunMu      sync.Mutex
	syncRuns       map[string]*activeSyncRun
	syncRunWG      sync.WaitGroup
	syncStopping   bool
	searchMu       sync.Mutex
	searchRuns     map[string]context.CancelFunc
	searchStopping bool
}

const (
	accountRefreshTTL          = 45 * time.Minute
	accountRefreshManualGap    = 30 * time.Second
	accountRefreshErrorBackoff = 10 * time.Minute
	accountRefreshRiskBackoff  = time.Hour
)

// retryAfterError is implemented by providers that return a precise server
// cooldown. It deliberately lives in the app layer so providers remain
// independent and no central provider-specific type switch is needed.
type retryAfterError interface {
	RetryAfter() time.Duration
}

func configKeys(config map[string]string) []string {
	keys := make([]string, 0, len(config))
	for key := range config {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func redactID(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(sum[:6])
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "invalid"
	}
	return u.Hostname()
}

// NewApp constructs the app (no side effects; wiring happens in startup).
func NewApp() *App { return &App{} }

// storeOrError keeps Wails bindings safe while startup is still in progress
// (or when startup failed before persistence could be opened).
func (a *App) storeOrError() (*store.Store, error) {
	if a == nil {
		return nil, errors.New("应用尚未初始化")
	}
	return a.ensurePersistence()
}

// ensurePersistence opens the Store at most once. Wails browser development
// mode can invoke bound methods while OnStartup is still being scheduled, so
// Store-backed read methods must not depend on the startup callback winning a
// race against the first frontend render.
func (a *App) ensurePersistence() (*store.Store, error) {
	if a == nil {
		return nil, errors.New("应用尚未初始化")
	}
	a.stateMu.RLock()
	st := a.store
	a.stateMu.RUnlock()
	if st != nil {
		return st, nil
	}

	a.persistMu.Lock()
	defer a.persistMu.Unlock()
	a.stateMu.RLock()
	st = a.store
	err := a.persistErr
	a.stateMu.RUnlock()
	if st != nil {
		return st, nil
	}
	if err != nil {
		return nil, err
	}

	configDir, err := config.UserConfigDir("Mnemo")
	if err != nil {
		configDir = "."
	}
	dataDir, err := config.DataDir("Mnemo", configDir)
	if err != nil {
		a.stateMu.Lock()
		a.persistErr = err
		a.stateMu.Unlock()
		return nil, err
	}
	secrets := config.LoadSecrets(dataDir)
	st, err = store.Open(dataDir)
	if err != nil {
		a.stateMu.Lock()
		a.persistErr = err
		a.stateMu.Unlock()
		return nil, err
	}
	st.SetAccountsDir(configDir)
	a.stateMu.Lock()
	a.dataDir = dataDir
	a.secrets = secrets
	a.store = st
	a.stateMu.Unlock()
	return st, nil
}

// appContext returns a non-nil context for provider/transfer work. Wails UI
// calls must use wailsContext instead, because a background context cannot be
// passed to runtime dialogs or event APIs.
func (a *App) appContext() context.Context {
	if a == nil {
		return context.Background()
	}
	a.stateMu.RLock()
	ctx := a.ctx
	a.stateMu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (a *App) wailsContext() (context.Context, bool) {
	if a == nil {
		return nil, false
	}
	a.stateMu.RLock()
	ctx := a.ctx
	a.stateMu.RUnlock()
	return ctx, ctx != nil
}

func (a *App) dataDirectory() string {
	if a == nil {
		return ""
	}
	a.stateMu.RLock()
	dir := a.dataDir
	a.stateMu.RUnlock()
	return dir
}

func (a *App) secretsSnapshot() config.Secrets {
	if a == nil {
		return config.Secrets{}
	}
	a.stateMu.RLock()
	secrets := a.secrets
	a.stateMu.RUnlock()
	return secrets
}

func (a *App) previewServer() *preview.Server {
	if a == nil {
		return nil
	}
	a.stateMu.RLock()
	p := a.preview
	a.stateMu.RUnlock()
	return p
}

func (a *App) downloadManager() *transfer.Manager {
	if a == nil {
		return nil
	}
	a.stateMu.RLock()
	dl := a.dl
	a.stateMu.RUnlock()
	return dl
}

func (a *App) uploadQueue() *transfer.UploadQueue {
	if a == nil {
		return nil
	}
	a.stateMu.RLock()
	uploads := a.uploads
	a.stateMu.RUnlock()
	return uploads
}

func (a *App) migrationEngine() *migrate.Engine {
	if a == nil {
		return nil
	}
	a.stateMu.RLock()
	eng := a.migrate
	a.stateMu.RUnlock()
	return eng
}

// startup initializes persistence, providers and transfer engines.
func (a *App) startup(ctx context.Context) {
	if a == nil {
		logging.Error("application startup skipped", "reason", "nil app")
		return
	}
	startupAt := time.Now()
	logging.Info("application startup started")
	a.stateMu.Lock()
	a.ctx = ctx
	a.stateMu.Unlock()
	st, err := a.ensurePersistence()
	if err != nil {
		logging.Error("persistence initialization failed", "error", err)
		panic(fmt.Errorf("store: %w", err))
	}
	dataDir := a.dataDirectory()
	secrets := a.secretsSnapshot()
	if err := logging.Configure(dataDir); err != nil {
		logging.Warn("persistent logging unavailable", "error", err, "data_dir", dataDir)
	} else {
		logging.Info("persistent logging enabled", "file", logging.Path())
	}
	if settings, settingsErr := st.GetSettings(); settingsErr == nil {
		if settings.LogLevel == "" {
			settings.LogLevel = "info"
		}
		if levelErr := logging.SetLevel(settings.LogLevel); levelErr != nil {
			logging.Warn("invalid persisted log level, using info", "value", settings.LogLevel, "error", levelErr)
			_ = logging.SetLevel("info")
		}
	} else {
		logging.Warn("failed to load persisted log level", "error", settingsErr)
	}

	// token resolver so drive ops can load sessions
	drive.SetPasswordResolver(st.PasswordForDrive)
	drive.SetTokenResolver(func(userID, driveID string) (*model.TokenInfo, error) {
		acc, err := st.GetAccount(userID)
		if err != nil {
			return nil, err
		}
		return drive.CloneToken(acc.Token), nil
	})
	drive.SetTokenUpdater(func(userID, driveID string, token *model.TokenInfo) error {
		if token == nil {
			return nil
		}
		acc, err := st.GetAccount(userID)
		if err != nil {
			return err
		}
		if acc.DriveID != "" && driveID != "" && acc.DriveID != driveID {
			return fmt.Errorf("账号驱动不匹配")
		}
		_, err = st.UpdateAccountSession(userID, token.LoginGeneration, func(current *model.Account) {
			next := drive.CloneToken(token)
			if current.Token.DailyDownloadDate > next.DailyDownloadDate || current.Token.DailyDownloadDate == next.DailyDownloadDate && current.Token.DailyDownloadUsed > next.DailyDownloadUsed {
				next.DailyDownloadDate, next.DailyDownloadUsed = current.Token.DailyDownloadDate, current.Token.DailyDownloadUsed
			}
			if current.Token.MonthlyDownloadMonth > next.MonthlyDownloadMonth || current.Token.MonthlyDownloadMonth == next.MonthlyDownloadMonth && current.Token.MonthlyDownloadUsed > next.MonthlyDownloadUsed {
				next.MonthlyDownloadMonth, next.MonthlyDownloadUsed = current.Token.MonthlyDownloadMonth, current.Token.MonthlyDownloadUsed
			}
			current.Token = next
		})
		return err
	})
	drive.SetOperationErrorHandler(a.handleDriveOperationError)
	drive.SetUploadWarningHandler(func(userID, driveID string, issue *model.OperationIssue) {
		a.emit("upload:warning", map[string]any{"userId": userID, "driveId": driveID, "issue": issue})
	})

	// secret resolver so providers can read OAuth client ids during refresh
	drive.SetSecretResolver(func(key string) string {
		switch key {
		case "onedrive_client_id":
			return secrets.OnedriveClientID
		case "dropbox_app_key":
			return secrets.DropboxAppKey
		case "dropbox_redirect_uri":
			return secrets.DropboxRedirectURI
		}
		return ""
	})

	// upload session persistence so providers can resume interrupted uploads
	store.InitUploadSessions(dataDir)
	drive.SetUploadSessionStore(uploadSessionAdapter{})
	drive.SetDeletionJournal(st)

	// Internal media/preview server. /local/ access is restricted to exact
	// registered files under the download directory. The application data
	// directory is excluded because it contains settings, logs and task state.
	dlDir, dirErr := transfer.DownloadDir(st)
	if dirErr != nil {
		logging.Warn("download directory is not configured correctly", "error", dirErr)
	}
	mediaProxy, err := preview.NewServer(dlDir)
	if err != nil {
		logging.Error("preview server initialization failed", "error", err)
		// preview is not optional for media playback; surface the error instead
		// of crashing silently on a nil Port access later.
		panic(fmt.Errorf("preview server: %w", err))
	}
	imageCacheDir := filepath.Join(dataDir, "cache", "images")
	imageCache, cacheErr := preview.NewImageCache(imageCacheDir)
	if cacheErr != nil {
		logging.Warn("image cache unavailable", "error", cacheErr)
	} else {
		mediaProxy.AddRoot(imageCacheDir)
	}
	a.stateMu.Lock()
	a.preview = mediaProxy
	a.imageCache = imageCache
	a.stateMu.Unlock()

	// download manager + upload queue
	downloads, err := transfer.NewManager(st, "", func(ev transfer.TaskEvent) {
		a.emit("transfer:event", ev)
	})
	if err != nil {
		logging.Error("download manager initialization failed", "error", err)
		panic(fmt.Errorf("download manager: %w", err))
	}
	downloads.SetDownloadBytesRecorder(a.recordAccountDownloadBytes)
	a.stateMu.Lock()
	a.dl = downloads
	a.stateMu.Unlock()
	uploads := transfer.NewUploadQueue(st, func(ev transfer.TaskEvent) {
		a.emit("transfer:event", ev)
	})
	a.stateMu.Lock()
	a.uploads = uploads
	a.stateMu.Unlock()

	// Keep one migration engine for the app lifetime so cancellation and
	// persisted jobs address the same in-memory registry.
	migrations := migrate.NewEngine(st, func(j *migrate.Job) {
		if j != nil {
			a.emit("migrate:progress", *j)
		}
	}, migrate.WithDownloadOptions(a.downloadOptions))
	a.stateMu.Lock()
	a.migrate = migrations
	a.stateMu.Unlock()
	// recover interrupted migrate jobs (mark as canceled, aligned with legacy)
	migrations.RecoverUnfinished()

	// provider identity dir (pikpak device ids)
	identityDir := filepath.Join(dataDir, "identity")
	_ = os.MkdirAll(identityDir, 0o755)
	pikpak.SetIdentityDir(identityDir)

	// apply persisted proxy so providers and the download engine honor it from
	// the very first request.
	if s, err := st.GetSettings(); err == nil && s.Proxy != "" {
		netx.SetGlobalProxy(s.Proxy)
	}
	// wire the upload rate getter so ProgressReader can throttle direct uploads
	driveutil.SetUploadRateGetter(netx.GlobalUploadRate)
	driveutil.SetUploadThrottle(netx.WaitGlobalUpload)
	if s, err := st.GetSettings(); err == nil {
		netx.SetGlobalUploadRate(s.MaxUploadSpeed)
	}

	logging.Info("application startup completed", "preview_port", mediaProxy.Port, "duration", logging.Duration(startupAt))
	if message := a.StartSyncScheduler(); message != "" {
		logging.Warn("sync scheduler startup failed", "error", message)
	}
	a.startAccountKeepAlive()
	a.emit("app:ready", map[string]any{"port": mediaProxy.Port})
}

// emit pushes an event to the frontend.
func (a *App) emit(name string, data any) {
	logging.Debug("frontend event emitted", "event", name)
	if ctx, ok := a.wailsContext(); ok {
		if account, ok := data.(*model.Account); ok {
			data = accountForDisplay(account)
		}
		runtime.EventsEmit(ctx, name, data)
	}
}

// shutdown is wired to Wails OnShutdown to release long-lived resources:
// the download manager, preview server and captcha server. Errors are logged to
// stderr because Wails ignores the returned error and we must not panic on
// the shutdown path.
func (a *App) Shutdown(ctx context.Context) {
	if a == nil {
		return
	}
	a.shutdownOnce.Do(func() {
		a.cancelAllSyncRuns()
		a.cancelAllSearches()
		a.CancelUpdate()
		a.previewStopping.Store(true)
		a.previewWindows.Range(func(_, value any) bool { value.(*previewProcess).cancel(); return true })
		shutdownAt := time.Now()
		logging.Info("application shutdown started")
		captcha.Close()
		a.stateMu.Lock()
		migrations, downloads, uploads, mediaProxy, imageCache, stop, keepAliveCancel := a.migrate, a.dl, a.uploads, a.preview, a.imageCache, a.schedStop, a.keepAliveCancel
		a.schedStop = nil
		a.keepAliveCancel = nil
		if stop != nil {
			close(stop)
		}
		a.stateMu.Unlock()
		if keepAliveCancel != nil {
			keepAliveCancel()
		}
		if migrations != nil {
			migrations.CancelAll()
		}
		a.syncRunWG.Wait()

		if downloads != nil {
			downloads.Shutdown()
		}
		if uploads != nil {
			uploads.Close()
		}
		if mediaProxy != nil {
			_ = mediaProxy.Close()
		}
		if imageCache != nil {
			imageCache.Close()
		}
		a.quitTray()
		logging.Info("application shutdown completed", "duration", logging.Duration(shutdownAt))
		logging.Close()
	})
}

// OpenBrowser opens a validated web URL in the system browser.
func (a *App) OpenBrowser(rawURL string) error {
	validated, err := validateExternalBrowserURL(rawURL)
	if err != nil {
		logging.Warn("external browser request rejected", "url_host", urlHost(rawURL), "error", err)
		return err
	}
	logging.Info("opening external browser", "url_host", validated.Hostname())
	if ctx, ok := a.wailsContext(); ok {
		runtime.BrowserOpenURL(ctx, validated.String())
		return nil
	}
	logging.Warn("external browser request skipped", "reason", "wails context unavailable")
	return errors.New("应用界面尚未初始化")
}

func validateExternalBrowserURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" {
		return nil, errors.New("外部链接无效")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return parsed, nil
	case "http":
		host := strings.ToLower(parsed.Hostname())
		ip := net.ParseIP(host)
		if host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return parsed, nil
		}
	}
	return nil, errors.New("仅允许 HTTPS 链接或本机 HTTP 回调")
}

// OpenPikPakCaptcha is retained as a legacy external-browser fallback. The
// normal login flow creates its callback session before it requests the
// challenge, then keeps the challenge embedded in the login page.
func (a *App) OpenPikPakCaptcha(url string) error {
	logging.Info("opening legacy PikPak captcha", "url_host", urlHost(url))
	return captcha.Open(url, func(session captcha.Session, token string) {
		logging.Info("PikPak captcha callback received", "session_id", session.ID, "has_token", token != "")
		a.emit("pikpak:captcha:completed", map[string]string{
			"session_id":    session.ID,
			"captcha_token": token,
		})
	})
}

// ShowPikPakCaptcha opens the challenge using the existing login session.
func (a *App) ShowPikPakCaptcha(sessionID, url string) (bool, error) {
	return captcha.Show(sessionID, url, filepath.Join(a.dataDirectory(), "pikpak-captcha"))
}

// ClosePikPakCaptcha closes both the challenge window and its callback session.
func (a *App) ClosePikPakCaptcha() {
	logging.Debug("closing PikPak captcha session")
	captcha.Close()
}

func (a *App) startPikPakCaptchaSession() (*captcha.Session, error) {
	logging.Debug("starting PikPak captcha session")
	return captcha.Start(func(session captcha.Session, token string) {
		logging.Info("PikPak captcha callback received", "session_id", session.ID, "has_token", token != "")
		a.emit("pikpak:captcha:completed", map[string]string{
			"session_id":    session.ID,
			"captcha_token": token,
		})
	})
}

// ProviderInfo is the JSON-safe projection of a provider registration exposed
// to the frontend (excludes func-typed Factory/Auth).
type ProviderInfo struct {
	ID           string             `json:"ID"`
	Meta         drive.Meta         `json:"Meta"`
	Capabilities drive.Capabilities `json:"Capabilities"`
	Login        drive.LoginConfig  `json:"Login"`
}

// ---- providers ----

// ListProviders 返回在役网盘的前端安全描述。
func (a *App) ListProviders() []ProviderInfo {
	regs := drive.All()
	out := make([]ProviderInfo, 0, len(regs))
	for _, r := range regs {
		out = append(out, ProviderInfo{ID: r.ID, Meta: r.Meta, Capabilities: r.Caps, Login: r.Login})
	}
	logging.Debug("providers listed", "count", len(out))
	return out
}

// GetPan189Captcha returns the latest captcha image data URL for 189 cloud.
func (a *App) GetPan189Captcha() string {
	return pan189.CaptchaImage()
}

// SendPan139SMS sends a direct-login or password-verification SMS code.
func (a *App) SendPan139SMS(username string) error {
	return pan139.RequestPan139SMS(context.Background(), username)
}

// SendPan189SMS returns a captcha image, or an empty string after sending.
func (a *App) SendPan189SMS(username, validateCode string) (string, error) {
	return pan189.RequestPan189SMS(context.Background(), username, validateCode)
}

// ProviderLogin performs a login for a provider with form config.
func (a *App) ProviderLogin(provider string, config map[string]string) (*model.Account, error) {
	config = maps.Clone(config)
	attemptID := strings.TrimSpace(config["oauth_attempt_id"])
	delete(config, "oauth_attempt_id")
	ctx, finish, err := a.beginLogin(attemptID)
	if err != nil {
		return nil, err
	}
	defer finish()
	expectedUser := strings.TrimSpace(config["reauth_user_id"])
	delete(config, "reauth_user_id")
	started := time.Now()
	logging.Info("provider login started", "provider", provider, "config_keys", configKeys(config), "has_captcha_token", strings.TrimSpace(config["captcha_token"]) != "")
	reg, ok := drive.Get(provider)
	if !ok {
		logging.Error("provider login rejected", "provider", provider, "reason", "unknown provider")
		return nil, fmt.Errorf("未知网盘: %s", provider)
	}
	if reg.Auth == nil {
		logging.Error("provider login rejected", "provider", provider, "reason", "auth unsupported")
		return nil, fmt.Errorf("%s 不支持此登录方式", provider)
	}
	// inject secrets
	if config == nil {
		config = map[string]string{}
	}
	passwordChoice, err := a.preparePasswordLogin(provider, expectedUser, config)
	if err != nil {
		return nil, err
	}
	var captchaSession *captcha.Session
	captchaVerified := strings.EqualFold(strings.TrimSpace(config["captcha_verified"]), "true")
	captchaNeedsConfirmation := strings.EqualFold(strings.TrimSpace(config["captcha_requires_confirmation"]), "true")
	if provider == model.ProviderPikpak && (!captchaVerified || captchaNeedsConfirmation) {
		// The bounded post-slider confirmation may ask for one fresh challenge.
		session, err := a.startPikPakCaptchaSession()
		if err != nil {
			logging.Error("PikPak captcha session initialization failed", "error", err)
			return nil, fmt.Errorf("PikPak 验证会话初始化失败: %w", err)
		}
		captchaSession = session
		// The callback must be set before PikPak issues its challenge URL; adding
		// it to an already-issued URL cannot change the provider-side redirect.
		config["captcha_redirect_uri"] = captcha.RedirectURI(*session)
	}
	if provider == model.ProviderThunder && strings.TrimSpace(config["refresh_token"]) == "" {
		session, err := a.startThunderVerification()
		if err != nil {
			return nil, err
		}
		captchaSession = session
		config["captcha_redirect_uri"] = captcha.RedirectURI(*session)
	}
	secrets := a.secretsSnapshot()
	if secrets.OnedriveClientID != "" {
		config["onedrive_client_id"] = secrets.OnedriveClientID
	}
	if secrets.DropboxAppKey != "" {
		config["dropbox_app_key"] = secrets.DropboxAppKey
	}
	if secrets.DropboxRedirectURI != "" {
		config["dropbox_redirect_uri"] = secrets.DropboxRedirectURI
	}
	tok, err := reg.Auth(ctx, drive.AuthRequest{
		Config: config,
		Open: func(url string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			ctx, ok := a.wailsContext()
			if !ok {
				return errors.New("应用尚未启动，无法打开登录页面")
			}
			runtime.BrowserOpenURL(ctx, url)
			return nil
		},
	})
	if err != nil {
		var thunderChallenge *thunder.VerificationRequiredError
		if captchaSession != nil && errors.As(err, &thunderChallenge) {
			return nil, fmt.Errorf("%w\nsession=%s", err, captchaSession.ID)
		}
		var challenge *pikpak.CaptchaRequiredError
		if captchaSession != nil && errors.As(err, &challenge) {
			logging.Info("provider login challenge required", "provider", provider, "session_id", captchaSession.ID)
			return nil, fmt.Errorf("%w\nsession=%s", err, captchaSession.ID)
		}
		logging.Warn("provider login failed", "provider", provider, "duration", logging.Duration(started))
		if captchaSession != nil {
			captcha.CloseSession(captchaSession.ID)
		}
		if password := config["password"]; password != "" && strings.Contains(err.Error(), password) {
			return nil, errors.New("登录失败，请核对账号和密码")
		}
		return nil, err
	}
	if captchaSession != nil {
		captcha.CloseSession(captchaSession.ID)
	}
	if tok == nil {
		logging.Error("provider login returned empty session", "provider", provider)
		return nil, fmt.Errorf("%s 登录未返回会话", provider)
	}
	// The registration that performed the login is authoritative. Do not let a
	// stale provider marker from an imported token route later requests to a
	// different driver.
	tok.TokenFrom = provider
	// Every provider must return a stable account identity. Normalize the
	// namespace here so a provider-specific login cannot create an empty or
	// cross-provider account key.
	accountID := model.StripUserID(provider, tok.UserID)
	if accountID == "" {
		logging.Error("provider login returned no account identity", "provider", provider)
		accountID = strings.TrimSpace(tok.ProviderAccountID)
	}
	if accountID == "" {
		return nil, fmt.Errorf("%s 登录成功但未返回账号标识", provider)
	}
	tok.ProviderAccountID = accountID
	tok.UserID = model.BuildUserID(provider, accountID)
	if tok.DefaultDriveID == "" {
		tok.DefaultDriveID = model.BuildDriveID(provider, accountID)
	}
	acc := &model.Account{
		UserID:  tok.UserID,
		DriveID: normalizedDriveID(provider, accountID, tok.DefaultDriveID),
		Token:   tok,
	}
	if acc.DriveID == "" {
		acc.DriveID = model.BuildDriveID(provider, tok.ProviderAccountID)
	}
	syncAccountUsage(acc)
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	if attemptID != "" {
		a.loginMu.Lock()
		defer a.loginMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if expectedUser != "" && acc.UserID != expectedUser {
		return nil, errors.New("授权返回的是另一个账号，请选择原账号后重试")
	}
	var loginBox *string
	if passwordChoice.active || (allowsPasswordLogin(provider) && store.HasSessionPassword(tok)) {
		if err := st.PrepareLoginPassword(acc, strings.TrimSpace(config["username"]), config["password"], passwordChoice.remember); err != nil {
			return nil, err
		}
		loginBox = &acc.LoginBox
	}
	if expectedUser != "" {
		updated, err := st.ReauthorizeLogin(expectedUser, acc.DriveID, tok, loginBox, passwordChoice.generation)
		if err != nil {
			return nil, fmt.Errorf("无法更新原账号: %w", err)
		}
		return a.finishReauthorization(updated), nil
	}
	acc.AuthState = ""
	if err := st.SaveLogin(acc, loginBox == nil); err != nil {
		logging.Error("provider account persistence failed", "provider", provider, "error", err)
		return nil, err
	}
	a.expiredAccounts.Delete(acc.UserID)
	if acc.Usage != nil && acc.Usage.Status == "available" {
		a.markAccountRefreshSuccess(acc.UserID)
	}
	logging.Info("provider login completed", "provider", provider, "account_id", redactID(accountID), "duration", logging.Duration(started))
	a.emit("account:changed", acc)
	return accountForDisplay(acc), nil
}

// SaveMountedAccount persists a mounted storage account (webdav/s3) from the
// connection form.
func (a *App) SaveMountedAccount(provider string, conn model.ConnConfig) (*model.Account, error) {
	started := time.Now()
	logging.Info("mounted account save started", "provider", provider, "endpoint_host", urlHost(conn.Endpoint))
	if provider != model.ProviderWebdav && provider != model.ProviderS3 {
		logging.Error("mounted account save rejected", "provider", provider, "reason", "unsupported provider")
		return nil, fmt.Errorf("仅支持挂载存储: %s", provider)
	}
	if err := drive.ValidateConnection(provider, &conn); err != nil {
		logging.Warn("mounted account validation failed", "provider", provider, "error", err)
		return nil, fmt.Errorf("连接校验失败: %w", err)
	}
	accountID := mountedAccountID(provider, conn)
	uid := model.BuildUserID(provider, accountID)
	tok := &model.TokenInfo{
		TokenFrom: provider,
		UserID:    uid,
		UserName:  conn.Name,
		Conn:      &conn,
	}
	acc := &model.Account{
		UserID:  uid,
		DriveID: model.BuildDriveID(provider, accountID),
		Token:   tok,
	}
	syncAccountUsage(acc)
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	if err := st.SaveAccount(acc); err != nil {
		logging.Error("mounted account persistence failed", "provider", provider, "error", err)
		return nil, err
	}
	a.expiredAccounts.Delete(acc.UserID)
	logging.Info("mounted account save completed", "provider", provider, "account_id", redactID(accountID), "duration", logging.Duration(started))
	a.emit("account:changed", acc)
	return accountForDisplay(acc), nil
}

// ReconnectMountedAccount 用新凭据验证原挂载，不修改连接目标和账号标识。
func (a *App) ReconnectMountedAccount(userID, accessKey, secret, sessionToken string) (*model.Account, error) {
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	account, err := st.GetAccount(userID)
	if err != nil {
		return nil, fmt.Errorf("无法读取原账号: %w", err)
	}
	provider := account.Provider()
	if account.Token == nil || account.Token.Conn == nil || (provider != model.ProviderWebdav && provider != model.ProviderS3) {
		return nil, errors.New("该账号不是挂载存储")
	}
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("请填写新的凭据")
	}
	token := *account.Token
	connection := *token.Conn
	connection.Password = secret
	if provider == model.ProviderS3 {
		if strings.TrimSpace(accessKey) == "" {
			return nil, errors.New("请填写 Access Key ID")
		}
		connection.Username = strings.TrimSpace(accessKey)
		connection.SessionToken = strings.TrimSpace(sessionToken)
	}
	if err := drive.ValidateConnection(provider, &connection); err != nil {
		return nil, fmt.Errorf("连接校验失败: %w", err)
	}
	token.Conn = &connection
	updated, err := st.ReauthorizeAccount(userID, account.DriveID, &token)
	if err != nil {
		return nil, fmt.Errorf("无法更新原账号: %w", err)
	}
	return a.finishReauthorization(updated), nil
}

func (a *App) finishReauthorization(account *model.Account) *model.Account {
	syncAccountUsage(account)
	a.expiredAccounts.Delete(account.UserID)
	a.markAccountRefreshSuccess(account.UserID)
	a.emit("account:changed", account)
	return accountForDisplay(account)
}

// RenameMountedAccount changes only the local display name of a WebDAV/S3
// mount. Its stable user/drive ids and encrypted connection credentials are
// intentionally preserved.
func (a *App) RenameMountedAccount(userID, name string) (*model.Account, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("网盘名称不能为空")
	}
	if len([]rune(name)) > 80 {
		return nil, fmt.Errorf("网盘名称不能超过 80 个字符")
	}
	for _, r := range name {
		if r == '\r' || r == '\n' || r == '\t' {
			return nil, fmt.Errorf("网盘名称不能包含换行或制表符")
		}
	}
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	acc, err := st.GetAccount(strings.TrimSpace(userID))
	if err != nil || acc == nil {
		return nil, fmt.Errorf("账号不存在")
	}
	provider := acc.Provider()
	if provider != model.ProviderWebdav && provider != model.ProviderS3 {
		return nil, fmt.Errorf("仅支持重命名 WebDAV/S3 挂载账号")
	}
	updated, err := st.RenameMountedAccount(acc.UserID, name)
	if err != nil {
		logging.Warn("mounted account rename failed", "provider", provider, "account_id", redactID(acc.UserID), "error", err)
		return nil, err
	}
	a.emit("account:changed", updated)
	logging.Info("mounted account renamed", "provider", provider, "account_id", redactID(acc.UserID))
	return accountForDisplay(updated), nil
}

// SetAccountCustomMeta saves custom display name and custom icon for any cloud account.
func (a *App) SetAccountCustomMeta(userID, customName, customIcon string) (*model.Account, error) {
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	updated, err := st.UpdateAccountCustomMeta(userID, customName, customIcon)
	if err != nil {
		logging.Warn("set account custom meta failed", "account_id", redactID(userID), "error", err)
		return nil, err
	}
	a.emit("account:changed", updated)
	logging.Info("account custom meta updated", "account_id", redactID(userID))
	return accountForDisplay(updated), nil
}

// ValidateMountedConnection tests a mounted storage connection (webdav/s3)
// without persisting the account, returning a descriptive error on failure.
func (a *App) ValidateMountedConnection(provider string, conn model.ConnConfig) error {
	if provider != model.ProviderWebdav && provider != model.ProviderS3 {
		return fmt.Errorf("仅支持挂载存储: %s", provider)
	}
	if err := drive.ValidateConnection(provider, &conn); err != nil {
		logging.Warn("mounted connection probe failed", "provider", provider, "endpoint_host", urlHost(conn.Endpoint), "error", err)
		return fmt.Errorf("连接测试失败: %w", err)
	}
	logging.Info("mounted connection probe succeeded", "provider", provider, "endpoint_host", urlHost(conn.Endpoint))
	return nil
}

// ValidateMountedWrite performs an explicitly requested S3 write probe. It
// does not persist an account or run during the normal login check.
func (a *App) ValidateMountedWrite(provider string, conn model.ConnConfig) error {
	if provider != model.ProviderS3 {
		return fmt.Errorf("当前网盘不支持可选写入验证")
	}
	if err := drive.ValidateWriteConnection(provider, &conn); err != nil {
		logging.Warn("mounted write validation failed", "provider", provider, "endpoint_host", urlHost(conn.Endpoint), "error", err)
		return err
	}
	logging.Info("mounted write validation completed", "provider", provider, "endpoint_host", urlHost(conn.Endpoint))
	return nil
}

// mountedAccountID namespaces mounted connections by their non-secret
// connection identity. Endpoint alone is insufficient when one server has
// multiple users, and a display name alone can collide as well.
func mountedAccountID(provider string, conn model.ConnConfig) string {
	pathKey := conn.BasePath
	if provider == model.ProviderWebdav {
		if strings.TrimSpace(conn.RootPath) != "" {
			pathKey = conn.RootPath
		}
	}
	identity := strings.Join([]string{
		provider,
		strings.TrimSpace(conn.Name),
		strings.TrimSpace(conn.Endpoint),
		strings.TrimSpace(conn.Username),
		strings.ToLower(strings.TrimSpace(conn.AuthType)),
		strings.TrimSpace(conn.Region),
		strings.TrimSpace(conn.Bucket),
		strings.TrimSpace(pathKey),
	}, "\x00")
	sum := sha256.Sum256([]byte(identity))
	return "mount-" + hex.EncodeToString(sum[:12])
}

// normalizedDriveID keeps provider-returned drive identities (notably the
// real Microsoft Graph drive id) while retaining the provider namespace used
// by the application and cache keys.
func normalizedDriveID(provider, accountID, preferred string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred != "" {
		if strings.HasPrefix(preferred, provider+":") {
			return preferred
		}
		return model.BuildDriveID(provider, preferred)
	}
	return model.BuildDriveID(provider, accountID)
}

// 仅将展示资料传给界面，连接凭据留在驱动层。
func accountForDisplay(account *model.Account) *model.Account {
	if account == nil {
		return nil
	}
	out := *account
	displayPasswordState(&out, account)
	if account.Token == nil {
		return &out
	}
	t := account.Token
	out.Token = &model.TokenInfo{
		TokenFrom: t.TokenFrom, ProviderAccountID: t.ProviderAccountID, UserID: t.UserID, UserName: t.UserName, NickName: t.NickName, Name: t.Name, Avatar: t.Avatar,
		ProviderDriveType: t.ProviderDriveType, DefaultDriveID: t.DefaultDriveID, ResourceDriveID: t.ResourceDriveID, BackupDriveID: t.BackupDriveID,
		TotalSize: t.TotalSize, UsedSize: t.UsedSize, FreeSize: t.FreeSize, QuotaUnlimited: t.QuotaUnlimited,
		VIPName: t.VIPName, VIPExpire: t.VIPExpire, VIPIcon: t.VIPIcon,
	}
	if t.Conn != nil {
		out.Token.Conn = &model.ConnConfig{Name: t.Conn.Name, Endpoint: t.Conn.Endpoint, AuthType: t.Conn.AuthType}
	}
	return &out
}

// ListAccounts returns all accounts.
func (a *App) ListAccounts() []*model.Account {
	st, err := a.storeOrError()
	if err != nil {
		return nil
	}
	list, err := st.ListAccounts()
	if err != nil {
		return nil
	}
	for i, acc := range list {
		syncAccountUsage(acc)
		snapshot := drive.CapabilitiesForAccount(acc)
		acc.CapabilityOverrides, acc.CapabilityStates = snapshot.Overrides, snapshot.States
		list[i] = accountForDisplay(acc)
	}
	logging.Debug("accounts listed", "count", len(list))
	return list
}

func todayDateKey() string {
	return time.Now().Format("2006-01-02")
}

func currentMonthKey() string {
	return time.Now().Format("2006-01")
}

func defaultDailyDownloadLimit(acc *model.Account) int64 {
	if acc == nil || acc.Token == nil {
		return 0
	}
	if acc.Token.DailyDownloadLimit > 0 {
		return acc.Token.DailyDownloadLimit
	}
	// PikPak 免费账号（无 VIP 且总空间 < 1 TB）每日下载流量限额 20 GB；VIP 账号不设日限额。
	if acc.Provider() == model.ProviderPikpak && strings.TrimSpace(acc.Token.VIPName) == "" && acc.Token.TotalSize < 1<<40 {
		return 20 << 30
	}
	return 0
}

func defaultMonthlyDownloadLimit(acc *model.Account) int64 {
	if acc == nil || acc.Token == nil {
		return 0
	}
	if acc.Token.MonthlyDownloadLimit > 0 {
		return acc.Token.MonthlyDownloadLimit
	}
	// PikPak 全账号（免费与会员）每月基础下行传输配额 4 TiB（自然月 1 日重置）。
	if acc.Provider() == model.ProviderPikpak {
		return 4 << 40
	}
	return 0
}

var downloadQuotaMu sync.Mutex

func (a *App) recordAccountDownloadBytes(userID string, delta int64, limitHit bool) {
	if a == nil || strings.TrimSpace(userID) == "" || (delta <= 0 && !limitHit) {
		return
	}
	st, err := a.storeOrError()
	if err != nil {
		return
	}
	downloadQuotaMu.Lock()
	defer downloadQuotaMu.Unlock()
	acc, err := st.GetAccount(userID)
	if err != nil || acc == nil || acc.Token == nil {
		return
	}
	dailyLimit := defaultDailyDownloadLimit(acc)
	monthlyLimit := defaultMonthlyDownloadLimit(acc)
	if dailyLimit <= 0 && monthlyLimit <= 0 {
		return
	}
	if dailyLimit > 0 {
		today := todayDateKey()
		if acc.Token.DailyDownloadDate != today {
			acc.Token.DailyDownloadDate = today
			acc.Token.DailyDownloadUsed = 0
		}
		acc.Token.DailyDownloadLimit = dailyLimit
		if delta > 0 {
			acc.Token.DailyDownloadUsed += delta
		}
		if limitHit && acc.Token.DailyDownloadUsed < dailyLimit {
			acc.Token.DailyDownloadUsed = dailyLimit
		}
		if acc.Token.DailyDownloadUsed > dailyLimit {
			acc.Token.DailyDownloadUsed = dailyLimit
		}
	}
	if monthlyLimit > 0 {
		month := currentMonthKey()
		if acc.Token.MonthlyDownloadMonth != month {
			acc.Token.MonthlyDownloadMonth = month
			acc.Token.MonthlyDownloadUsed = 0
		}
		acc.Token.MonthlyDownloadLimit = monthlyLimit
		if delta > 0 {
			acc.Token.MonthlyDownloadUsed += delta
		}
		if limitHit && dailyLimit == 0 && acc.Token.MonthlyDownloadUsed < monthlyLimit {
			acc.Token.MonthlyDownloadUsed = monthlyLimit
		}
		if acc.Token.MonthlyDownloadUsed > monthlyLimit {
			acc.Token.MonthlyDownloadUsed = monthlyLimit
		}
	}
	syncAccountUsage(acc)
	acc, err = st.UpdateAccountSession(userID, acc.Token.LoginGeneration, func(current *model.Account) {
		current.Token.DailyDownloadDate, current.Token.DailyDownloadUsed, current.Token.DailyDownloadLimit = acc.Token.DailyDownloadDate, acc.Token.DailyDownloadUsed, acc.Token.DailyDownloadLimit
		current.Token.MonthlyDownloadMonth, current.Token.MonthlyDownloadUsed, current.Token.MonthlyDownloadLimit = acc.Token.MonthlyDownloadMonth, acc.Token.MonthlyDownloadUsed, acc.Token.MonthlyDownloadLimit
		syncAccountUsage(current)
	})
	if err != nil {
		logging.Warn("download quota persistence failed", "account_id", redactID(userID), "error", err)
		return
	}
	a.emit("account:changed", acc)
}

func syncAccountUsage(acc *model.Account) {
	if acc == nil {
		return
	}
	if acc.Token != nil && acc.Token.FamilyTotalSize > 0 && (acc.Provider() == model.ProviderPan139 || acc.Provider() == model.ProviderPan189) {
		used := max(0, min(acc.Token.FamilyUsedSize, acc.Token.FamilyTotalSize))
		acc.FamilyUsage = &model.Quota{Type: "family", Status: "available", Size: acc.Token.FamilyTotalSize, SizeStr: model.FormatBytes(acc.Token.FamilyTotalSize), Used: used, UsedStr: model.FormatBytes(used)}
	} else {
		acc.FamilyUsage = nil
	}
	if dailyLimit := defaultDailyDownloadLimit(acc); dailyLimit > 0 {
		today := todayDateKey()
		used := int64(0)
		if acc.Token.DailyDownloadDate == today && acc.Token.DailyDownloadUsed > 0 {
			used = min(acc.Token.DailyDownloadUsed, dailyLimit)
		}
		desc := "免费账号每日下载限额（00:00 重置）"
		if used >= dailyLimit {
			desc = "今日免费下载额度已用完，请明日重试或升级会员"
		}
		acc.DownloadQuota = &model.Quota{
			Type:        "daily_download",
			Status:      "available",
			Size:        dailyLimit,
			SizeStr:     model.FormatBytes(dailyLimit),
			Used:        used,
			UsedStr:     model.FormatBytes(used),
			Description: desc,
		}
	} else {
		acc.DownloadQuota = nil
	}
	if monthlyLimit := defaultMonthlyDownloadLimit(acc); monthlyLimit > 0 {
		month := currentMonthKey()
		used := int64(0)
		if acc.Token.MonthlyDownloadMonth == month && acc.Token.MonthlyDownloadUsed > 0 {
			used = min(acc.Token.MonthlyDownloadUsed, monthlyLimit)
		}
		desc := "自然月下行下载限额（每月 1 日重置）"
		if used >= monthlyLimit {
			desc = "本月下行下载额度已用完，请下月重置后重试或购买流量包"
		}
		acc.MonthlyDownloadQuota = &model.Quota{
			Type:        "monthly_download",
			Status:      "available",
			Size:        monthlyLimit,
			SizeStr:     model.FormatBytes(monthlyLimit),
			Used:        used,
			UsedStr:     model.FormatBytes(used),
			Description: desc,
		}
	} else {
		acc.MonthlyDownloadQuota = nil
	}
	if acc.Usage == nil {
		acc.Usage = &model.Quota{Type: "account", Status: "unknown"}
	}
	if acc.Provider() == model.ProviderLanzou || (acc.Token != nil && acc.Token.QuotaUnlimited) {
		acc.Usage.Type = "unlimited"
		acc.Usage.Size = 0
		acc.Usage.SizeStr = ""
		if acc.Token != nil && acc.Token.UsedSize > 0 {
			acc.Usage.Used = acc.Token.UsedSize
			acc.Usage.UsedStr = model.FormatBytes(acc.Token.UsedSize)
		} else {
			acc.Usage.Used = 0
			acc.Usage.UsedStr = ""
		}
		acc.Usage.Status = "available"
		acc.Usage.Description = "无限空间"
		return
	}
	acc.Usage.Type = "account"
	if acc.Token == nil || acc.Token.TotalSize <= 0 || acc.Provider() == model.ProviderPan189 && !acc.Token.FamilyQuotaSeparated {
		acc.Usage.Size = 0
		acc.Usage.SizeStr = ""
		acc.Usage.Used = 0
		acc.Usage.UsedStr = ""
		if acc.Usage.Status != "rate_limited" && acc.Usage.Status != "error" {
			acc.Usage.Status = "unsupported"
			acc.Usage.Description = "暂无容量信息"
		}
		return
	}
	total := acc.Token.TotalSize
	used := acc.Token.UsedSize
	if used <= 0 && acc.Token.FreeSize > 0 && acc.Token.FreeSize < total {
		used = total - acc.Token.FreeSize
	}
	if used < 0 {
		used = 0
	}
	if used > total {
		used = total
	}
	acc.Usage.Size = total
	acc.Usage.SizeStr = model.FormatBytes(total)
	acc.Usage.Used = used
	acc.Usage.UsedStr = model.FormatBytes(used)
	if acc.Usage.Status == "" || acc.Usage.Status == "unknown" || acc.Usage.Status == "unsupported" {
		acc.Usage.Status = "available"
		acc.Usage.Description = ""
	}
}

func markQuotaRefreshSuccess(acc *model.Account) {
	if acc == nil {
		return
	}
	syncAccountUsage(acc)
	if acc.Usage == nil {
		return
	}
	if acc.Usage.Type == "unlimited" {
		acc.Usage.Status = "available"
		acc.Usage.Description = "无限空间"
		acc.Usage.UpdatedAt = time.Now().Unix()
		return
	}
	if acc.Usage.Size > 0 {
		acc.Usage.Status = "available"
		acc.Usage.Description = ""
	} else {
		acc.Usage.Status = "unsupported"
		acc.Usage.Description = "暂无容量信息"
	}
	acc.Usage.UpdatedAt = time.Now().Unix()
}

func markQuotaRefreshFailure(acc *model.Account, err error) {
	if acc == nil {
		return
	}
	syncAccountUsage(acc)
	if acc.Usage == nil {
		return
	}
	if acc.Usage.Type == "unlimited" {
		return
	}
	if errors.Is(err, drive.ErrUnauthorized) {
		acc.Usage.Status = "expired"
		acc.Usage.Description = "登录已失效，请重新登录"
		return
	}
	message := strings.ToLower(fmt.Sprint(err))
	for _, marker := range []string{"429", "too many", "rate limit", "risk", "captcha", "风控", "频繁", "限流"} {
		if strings.Contains(message, marker) {
			acc.Usage.Status = "rate_limited"
			acc.Usage.Description = "刷新受限"
			return
		}
	}
	acc.Usage.Status = "error"
	acc.Usage.Description = "刷新失败"
}

func (a *App) accountRefreshCached(userID string) bool {
	now := time.Now()
	a.accountRefreshMu.Lock()
	defer a.accountRefreshMu.Unlock()
	if last := a.accountRefreshLast[userID]; !last.IsZero() && now.Sub(last) < accountRefreshTTL {
		return true
	}
	return now.Before(a.accountRefreshRetryAfter[userID])
}

func (a *App) markAccountRefreshSuccess(userID string) {
	a.accountRefreshMu.Lock()
	defer a.accountRefreshMu.Unlock()
	if a.accountRefreshLast == nil {
		a.accountRefreshLast = make(map[string]time.Time)
	}
	if a.accountRefreshRetryAfter == nil {
		a.accountRefreshRetryAfter = make(map[string]time.Time)
	}
	a.accountRefreshLast[userID] = time.Now()
	delete(a.accountRefreshRetryAfter, userID)
}

func (a *App) markAccountRefreshFailure(userID string, err error) {
	backoff := accountRefreshErrorBackoff
	msg := strings.ToLower(fmt.Sprint(err))
	for _, marker := range []string{"429", "too many", "rate limit", "risk", "captcha", "风控", "频繁", "限流"} {
		if strings.Contains(msg, marker) {
			backoff = accountRefreshRiskBackoff
			break
		}
	}
	var retryAfter retryAfterError
	if errors.As(err, &retryAfter) {
		if requested := retryAfter.RetryAfter(); requested > backoff {
			backoff = requested
		}
	}
	a.accountRefreshMu.Lock()
	defer a.accountRefreshMu.Unlock()
	if a.accountRefreshRetryAfter == nil {
		a.accountRefreshRetryAfter = make(map[string]time.Time)
	}
	a.accountRefreshRetryAfter[userID] = time.Now().Add(backoff)
}

// RefreshAccount silently refreshes an account's quota + profile from the
// provider, persists the updated token, and returns the refreshed account.
// The frontend calls this during startup or an explicit user refresh.
func (a *App) RefreshAccount(userID string) (*model.Account, error) {
	account, err := a.refreshAccount(a.appContext(), userID, true)
	return accountForDisplay(account), err
}

// refreshAccount 执行一次账号刷新。只有驱动明确返回 ErrUnauthorized 时才会
// 移除本机账号；网络异常、限流和服务端错误仍会保留账号并进入冷却期。
func (a *App) refreshAccount(ctx context.Context, userID string, removeOnUnauthorized bool) (*model.Account, error) {
	started := time.Now()
	logging.Debug("account refresh started", "account_id", redactID(userID))
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	acc, err := st.GetAccount(userID)
	if err != nil || acc == nil {
		return nil, fmt.Errorf("账号不存在")
	}
	syncAccountUsage(acc)
	if a.accountRefreshCached(userID) {
		if acc.Usage != nil && (acc.Usage.Status == "rate_limited" || acc.Usage.Status == "error") {
			return acc, errors.New("账号检查失败，正在等待重试")
		}
		return acc, nil
	}
	if acc.Token == nil {
		return nil, errors.New("账号缺少凭据")
	}
	generation := acc.Token.LoginGeneration
	value, err, _ := a.accountRefreshGroup.Do(fmt.Sprintf("%s:%d", userID, generation), func() (any, error) {
		current, getErr := st.GetAccount(userID)
		if getErr != nil || current == nil || current.Token == nil || current.Token.LoginGeneration != generation {
			return nil, fmt.Errorf("账号不存在")
		}
		if a.accountRefreshCached(userID) {
			syncAccountUsage(current)
			return current, nil
		}
		tok, refreshErr := drive.RefreshAccountContext(ctx, userID, current.DriveID)
		latest, lookupErr := st.GetAccount(userID)
		if lookupErr != nil || latest.Token == nil || latest.Token.LoginGeneration != generation {
			return nil, errors.New("账号已移除或重新登录，已忽略旧的刷新结果")
		}
		if refreshErr != nil {
			if removeOnUnauthorized && errors.Is(refreshErr, drive.ErrUnauthorized) {
				a.handleDriveOperationError(userID, current.DriveID, refreshErr)
				return nil, fmt.Errorf("网盘登录凭据已失效，账号和任务已保留，请重新授权: %w", refreshErr)
			}
			a.markAccountRefreshFailure(userID, refreshErr)
			current, saveErr := st.UpdateAccountSession(userID, generation, func(account *model.Account) { markQuotaRefreshFailure(account, refreshErr) })
			if saveErr != nil {
				return nil, errors.Join(refreshErr, saveErr)
			}
			a.emit("account:changed", current)
			logging.Warn("account refresh failed", "account_id", redactID(userID), "error", refreshErr, "duration", logging.Duration(started))
			return current, refreshErr
		}
		if tok != nil {
			provider := tok.TokenFrom
			if provider == "" {
				provider = model.ResolveProviderFromUserID(current.UserID)
			}
			accountID := model.StripUserID(provider, tok.UserID)
			if accountID == "" {
				accountID = tok.ProviderAccountID
			}
			current.DriveID = normalizedDriveID(provider, accountID, tok.DefaultDriveID)
		}
		current, saveErr := st.UpdateAccountSession(userID, generation, func(account *model.Account) {
			if tok != nil && account.Token.AccessToken == tok.AccessToken && account.Token.RefreshToken == tok.RefreshToken {
				account.DriveID = current.DriveID
			}
			markQuotaRefreshSuccess(account)
			account.AuthState = ""
		})
		if saveErr != nil {
			return nil, fmt.Errorf("保存账号失败: %w", saveErr)
		}
		a.expiredAccounts.Delete(userID)
		a.markAccountRefreshSuccess(userID)
		a.emit("account:changed", current)
		return current, nil
	})
	if value != nil {
		acc = value.(*model.Account)
	}
	if err != nil {
		return acc, err
	}
	logging.Debug("account refresh completed", "account_id", redactID(userID), "duration", logging.Duration(started))
	return acc, nil
}

// RefreshAccountNow bypasses the normal success TTL for startup/manual refresh.
// It keeps server cooldowns and a short per-account manual gap.
func (a *App) RefreshAccountNow(userID string) (*model.Account, error) {
	now := time.Now()
	a.accountRefreshMu.Lock()
	if until := a.accountRefreshRetryAfter[userID]; now.Before(until) {
		a.accountRefreshMu.Unlock()
		reason := "上次检查失败"
		if st, err := a.storeOrError(); err == nil {
			if acc, err := st.GetAccount(userID); err == nil && acc.Usage != nil && acc.Usage.Status == "rate_limited" {
				reason = "上次检查受到限流"
			}
		}
		return nil, fmt.Errorf("%s，当前处于请求冷却期，请在 %s 后重试", reason, until.Format("01-02 15:04:05"))
	}
	last := a.accountRefreshLast[userID]
	if !last.IsZero() && now.Sub(last) < accountRefreshManualGap {
		a.accountRefreshMu.Unlock()
		return nil, fmt.Errorf("最近一次检查已完成，请在 %s 后重试", last.Add(accountRefreshManualGap).Format("15:04:05"))
	}
	delete(a.accountRefreshLast, userID)
	a.accountRefreshMu.Unlock()
	return a.RefreshAccount(userID)
}

func (a *App) AccountRecordCounts(userID string) (store.AccountRecordCounts, error) {
	st, err := a.storeOrError()
	if err != nil {
		return store.AccountRecordCounts{}, err
	}
	return st.AccountRecordCounts(userID)
}

// RemoveAccount deletes an account.
func (a *App) RemoveAccount(userID string) error {
	logging.Info("account removal started", "account_id", redactID(userID))
	unlock, err := drive.LockTarget(a.appContext(), userID, "", "share-import", "")
	if err != nil {
		return err
	}
	defer unlock()
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	if err := st.DeleteAccount(userID); err != nil {
		logging.Warn("account removal failed", "account_id", redactID(userID), "error", err)
		return err
	}
	var cleanupErrors []error
	if err := st.DeleteDirectoryCachesForAccount(userID); err != nil {
		cleanupErrors = append(cleanupErrors, err)
		logging.Warn("removed account cache cleanup failed", "account_id", redactID(userID), "error", err)
	}
	if err := st.ClearDeletionRecordsForAccount(userID); err != nil {
		logging.Warn("removed account deletion history cleanup failed", "account_id", redactID(userID), "error", err)
		cleanupErrors = append(cleanupErrors, err)
	}
	if err := st.ClearFinishedShareImportsForAccount(userID); err != nil {
		logging.Warn("removed account share import cleanup failed", "account_id", redactID(userID), "error", err)
		cleanupErrors = append(cleanupErrors, err)
	}
	a.accountRefreshMu.Lock()
	delete(a.accountRefreshLast, userID)
	delete(a.accountRefreshRetryAfter, userID)
	a.accountRefreshMu.Unlock()
	a.expiredAccounts.Delete(userID)
	a.changeFeeds.Range(func(key, _ any) bool {
		if key.(changeKey).user == userID {
			a.changeFeeds.Delete(key)
		}
		return true
	})
	a.emit("account:changed", map[string]string{"removed": userID})
	logging.Info("account removal completed", "account_id", redactID(userID))
	if len(cleanupErrors) > 0 {
		return fmt.Errorf("账号已移除，部分本地记录未清理: %w", errors.Join(cleanupErrors...))
	}
	return nil
}

// handleDriveOperationError preserves account identity, download/upload
// checkpoints and cache when a provider confirms that its credentials are
// invalid. Reauthorizing the same provider identity can then resume work.
func (a *App) handleDriveOperationError(userID, driveID string, operationErr error) {
	if a == nil || strings.TrimSpace(userID) == "" || !errors.Is(operationErr, drive.ErrUnauthorized) {
		return
	}
	if _, loaded := a.expiredAccounts.LoadOrStore(userID, struct{}{}); loaded {
		return
	}
	st, err := a.storeOrError()
	if err != nil {
		a.expiredAccounts.Delete(userID)
		logging.Warn("expired account store unavailable", "account_id", redactID(userID), "error", err)
		return
	}
	account, err := st.GetAccount(userID)
	if err != nil || account == nil {
		a.expiredAccounts.Delete(userID)
		return
	}
	if driveID != "" && account.DriveID != "" && driveID != account.DriveID {
		a.expiredAccounts.Delete(userID)
		logging.Warn("expired account drive mismatch", "account_id", redactID(userID))
		return
	}
	if account.Token == nil {
		a.expiredAccounts.Delete(userID)
		return
	}
	account, err = st.UpdateAccountSession(userID, account.Token.LoginGeneration, func(current *model.Account) { current.AuthState = "reauth_required" })
	if err != nil {
		a.expiredAccounts.Delete(userID)
		logging.Warn("expired account status persistence failed", "account_id", redactID(userID), "error", err)
		return
	}
	a.markAccountRefreshFailure(userID, operationErr)
	provider := account.Provider()
	name := strings.TrimSpace(account.CustomName)
	if name == "" && account.Token != nil {
		for _, candidate := range []string{account.Token.NickName, account.Token.UserName, account.Token.Name} {
			if name = strings.TrimSpace(candidate); name != "" {
				break
			}
		}
	}
	a.emit("account:changed", account)
	a.emit("account:expired", map[string]string{
		"userId": userID, "driveId": account.DriveID, "provider": provider,
		"accountName": name, "preserved": "true",
	})
	logging.Warn("expired account marked for reauthorization", "provider", provider, "account_id", redactID(userID))
}

// GetSettings loads app settings.
func (a *App) GetSettings() (store.Settings, error) {
	st, err := a.storeOrError()
	if err != nil {
		return store.Settings{}, err
	}
	return st.GetSettings()
}

// GetDownloadDirectory exposes the effective directory without replacing the
// empty system-default preference with a hardcoded path in settings.json.
func (a *App) GetDownloadDirectory() (string, error) {
	if dl := a.downloadManager(); dl != nil {
		return dl.Directory()
	}
	st, err := a.storeOrError()
	if err != nil {
		return "", err
	}
	return transfer.DownloadDir(st)
}

// OpenDownloadDirectory also creates a missing valid directory before opening
// it, so the system-default "Open" action works before the first download.
func (a *App) OpenDownloadDirectory() error {
	dir, err := a.GetDownloadDirectory()
	if err != nil {
		return err
	}
	if err := config.EnsureDownloadDir(dir); err != nil {
		return err
	}
	a.RevealInFolder(dir)
	return nil
}

// SaveSettings persists settings and applies runtime-relevant changes.
func (a *App) SaveSettings(s store.Settings) error {
	logging.Info("settings save started", "download_dir_configured", strings.TrimSpace(s.DownloadDir) != "", "proxy_configured", strings.TrimSpace(s.Proxy) != "", "max_concurrent_downloads", s.MaxConcurrentDownloads, "max_upload_speed", s.MaxUploadSpeed)
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	s.DownloadDir, err = config.NormalizeDownloadDir(s.DownloadDir)
	if err != nil {
		return err
	}
	resolvedDir := s.DownloadDir
	if resolvedDir == "" {
		resolvedDir, err = config.DefaultDownloadDir()
		if err != nil {
			return err
		}
	}
	if err := config.EnsureDownloadDir(resolvedDir); err != nil {
		return err
	}
	if s.LogLevel == "" {
		s.LogLevel = "info"
	}
	if err := logging.SetLevel(s.LogLevel); err != nil {
		return err
	}
	if err := st.SetSettings(s); err != nil {
		logging.Warn("settings persistence failed", "error", err)
		return err
	}
	dl := a.downloadManager()
	mediaProxy := a.previewServer()
	// apply download directory at runtime
	if dl != nil {
		oldDir, oldErr := dl.Directory()
		if err := dl.SetDir(resolvedDir); err != nil {
			return err
		}
		if mediaProxy != nil && (oldErr != nil || oldDir != resolvedDir) {
			mediaProxy.SetRoots(resolvedDir)
		}
	}
	// apply concurrency limit at runtime
	if s.MaxConcurrentDownloads > 0 {
		if dl != nil {
			dl.SetConcurrency(s.MaxConcurrentDownloads)
		}
		if uploads := a.uploadQueue(); uploads != nil {
			uploads.SetConcurrency(s.MaxConcurrentDownloads)
		}
	}
	if dl != nil {
		dl.SetDownloadSpeed(s.MaxDownloadSpeed)
	}
	// apply proxy globally (affects netx clients + download engine)
	netx.SetGlobalProxy(s.Proxy)
	// apply upload speed cap at runtime (direct uploads via ProgressReader)
	netx.SetGlobalUploadRate(s.MaxUploadSpeed)
	logging.Info("settings save completed")
	return nil
}

// GetLogPath returns the active persistent log file path.
func (a *App) GetLogPath() string { return logging.Path() }

// LogFrontend forwards structured frontend diagnostics into the same
// persistent log used by backend operations. The message and fields are
// sanitized by the logging package before they are written.
func (a *App) LogFrontend(level, scope, message string, fields map[string]string) {
	args := make([]any, 0, len(fields)*2+2)
	args = append(args, "scope", scope)
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := fields[key]
		args = append(args, key, value)
	}
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error":
		logging.Error(message, args...)
	case "warning", "warn":
		logging.Warn(message, args...)
	case "debug":
		logging.Debug(message, args...)
	default:
		logging.Info(message, args...)
	}
}

// ClearLogs removes the active log and starts a fresh file.
func (a *App) ClearLogs() error { return logging.Clear() }

// ExportLogs copies the active log to a user-selected destination and returns
// the destination path. The dialog is intentionally native for all platforms.
func (a *App) ExportLogs() (string, error) {
	path := logging.Path()
	if path == "" {
		return "", errors.New("persistent logging is not initialized")
	}
	ctx, ok := a.wailsContext()
	if !ok {
		return "", errors.New("application UI is not initialized")
	}
	destination, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		Title:           "Export Mnemo Log",
		DefaultFilename: "mnemo.log",
		Filters:         []runtime.FileFilter{{DisplayName: "Log files (*.log)", Pattern: "*.log"}},
	})
	if err != nil || destination == "" {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(destination, data, 0o600); err != nil {
		return "", err
	}
	logging.Info("log file exported", "destination", destination)
	return destination, nil
}

// GetDirectoryCache returns a persisted directory snapshot. The key is
// supplied by the frontend and includes provider/account/mode/ directory
// identity, so snapshots from different accounts cannot be mixed.
func (a *App) GetDirectoryCache(key string) []model.File {
	st, err := a.storeOrError()
	if err != nil || strings.TrimSpace(key) == "" {
		return nil
	}
	list, err := st.LoadDirectoryCache(key)
	if err != nil {
		return nil
	}
	return list
}

// SaveDirectoryCache stores one directory snapshot under the install-local
// data/cache directory.
func (a *App) SaveDirectoryCache(key string, files []model.File) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("缓存键为空")
	}
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	return st.SaveDirectoryCache(key, files)
}

func (a *App) SaveDirectoryCachePage(key string, files []model.File, nextMarker string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("缓存键为空")
	}
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	return st.SaveDirectoryCachePage(key, files, nextMarker)
}

// DeleteDirectoryCache invalidates one persisted directory snapshot.
func (a *App) DeleteDirectoryCache(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("缓存键为空")
	}
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	return st.DeleteDirectoryCache(key)
}

// ClearCache removes directory/list cache only; account credentials and
// transfer/playback history remain intact.
func (a *App) ClearCache() error {
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	if err := st.ClearCache(); err != nil {
		return err
	}
	drive.ClearFileMetaCache()
	a.emit("cache:cleared", nil)
	return nil
}

// ---- transfer bindings ----

// DownloadFile enqueues a download.
func (a *App) DownloadFile(userID, driveID string, f model.File) (*model.DownloadTask, error) {
	logging.Info("download enqueue requested", "account_id", redactID(userID), "drive_id", redactID(driveID), "file_id", redactID(f.FileID), "size", f.Size)
	dl := a.downloadManager()
	if dl == nil {
		return nil, errors.New("下载服务未启动")
	}
	task, err := dl.AddDownload(userID, driveID, f)
	if err != nil {
		logging.Warn("download enqueue failed", "error", err)
	} else if task != nil {
		logging.Info("download enqueued", "task_id", task.ID)
	}
	return task, err
}

func (a *App) DownloadFolder(userID, driveID string, f model.File, skipExisting bool) (bool, error) {
	dl := a.downloadManager()
	if dl == nil {
		return false, errors.New("下载服务未启动")
	}
	_, skipped, err := dl.AddDownloadFolder(userID, driveID, f, skipExisting)
	return skipped, err
}

// PinFileSnapshot keeps the exact list-row metadata available for a provider
// before preview/player code resolves an authenticated URL by file ID.
func (a *App) PinFileSnapshot(userID string, driveID string, f model.File) {
	drive.RememberFile(userID, driveID, f)
}

// DownloadURL enqueues a direct URL download.
func (a *App) DownloadURL(name, url string, headers map[string]string) (*model.DownloadTask, error) {
	logging.Info("direct URL download requested", "name", name, "url_host", urlHost(url), "header_count", len(headers))
	dl := a.downloadManager()
	if dl == nil {
		return nil, errors.New("下载服务未启动")
	}
	task, err := dl.AddDownloadURL(name, url, headers)
	if err != nil {
		logging.Warn("direct URL download enqueue failed", "error", err)
	} else if task != nil {
		logging.Info("direct URL download enqueued", "task_id", task.ID)
	}
	return task, err
}

// ListDownloads lists download tasks.
func (a *App) ListDownloads() []model.DownloadTask {
	dl := a.downloadManager()
	if dl == nil {
		return nil
	}
	return dl.List()
}

// PauseDownload pauses a task.
func (a *App) PauseDownload(id string) {
	if dl := a.downloadManager(); dl != nil {
		dl.Pause(id)
	}
}

// ResumeDownload resumes a task.
func (a *App) ResumeDownload(id string) {
	if dl := a.downloadManager(); dl != nil {
		dl.Resume(id)
	}
}

// CancelDownload cancels a task.
func (a *App) CancelDownload(id string) {
	if dl := a.downloadManager(); dl != nil {
		dl.Cancel(id)
	}
}

// RemoveDownload 移除独立记录或整组文件夹下载。
func (a *App) RemoveDownload(id string) error {
	if dl := a.downloadManager(); dl != nil {
		return dl.Remove(id)
	}
	return errors.New("下载服务尚未就绪")
}

// PrioritizeDownload 返回本次实际暂停的独立任务数量。
func (a *App) PrioritizeDownload(id string) int {
	if dl := a.downloadManager(); dl != nil {
		return dl.Prioritize(id)
	}
	return -1
}

// ClearDownloads removes finished tasks.
func (a *App) ClearDownloads() {
	if dl := a.downloadManager(); dl != nil {
		dl.ClearCompleted()
	}
}

// UploadFiles enqueues uploads.
func canonicalUploadParent(userID, driveID, parentID string) string {
	if strings.TrimSpace(parentID) != "" && strings.TrimSpace(parentID) != "root" {
		return parentID
	}
	if root, err := drive.RootID(userID, driveID); err == nil && root != "" {
		return root
	}
	return parentID
}

// UploadFiles enqueues local files or folders for upload. conflictPolicy
// controls behavior when a same-name file already exists remotely:// "overwrite" (default), "rename" (keep both, append suffix), "skip".
func (a *App) UploadFiles(userID, driveID, parentID, conflictPolicy string, localPaths []string) []*model.UploadingUI {
	logging.Info("upload enqueue requested", "account_id", redactID(userID), "drive_id", redactID(driveID), "parent_id", redactID(parentID), "conflict_policy", conflictPolicy, "path_count", len(localPaths))
	uploads := a.uploadQueue()
	if uploads == nil {
		return nil
	}
	// The frontend can briefly still hold the generic "root" sentinel while
	// provider metadata is loading. Canonicalize it before the asynchronous
	// queue starts resolving the remote parent.
	parentID = canonicalUploadParent(userID, driveID, parentID)
	items, scanErr := uploads.AddFilesChecked(userID, driveID, parentID, conflictPolicy, localPaths)
	if scanErr != nil {
		logging.Warn("upload selection rejected", "error", scanErr)
		a.emit("upload:scan-error", map[string]string{"error": scanErr.Error()})
	}
	logging.Info("upload items enqueued", "count", len(items))
	return items
}

// ValidateUploadFiles checks selected local files against the optional target
// provider policy before the frontend opens a conflict dialog or adds queue
// jobs. UploadOneFile validates again when the worker actually starts.
func (a *App) ValidateUploadFiles(userID, driveID string, localPaths []string) error {
	logging.Debug("upload selection validation requested", "account_id", redactID(userID), "drive_id", redactID(driveID), "path_count", len(localPaths))
	items, err := collectUploadValidationItems(localPaths)
	if err != nil {
		return err
	}
	return drive.ValidateUploadItems(userID, driveID, items)
}

func collectUploadValidationItems(localPaths []string) ([]drive.UploadValidationItem, error) {
	if len(localPaths) == 0 {
		return nil, errors.New("未选择上传文件")
	}
	items := make([]drive.UploadValidationItem, 0, len(localPaths))
	for _, rawPath := range localPaths {
		localPath := strings.TrimSpace(rawPath)
		if localPath == "" {
			return nil, errors.New("待上传文件无效")
		}
		info, err := os.Stat(localPath)
		if err != nil {
			return nil, fmt.Errorf("无法读取待上传文件: %w", err)
		}
		if !info.IsDir() {
			items = append(items, drive.UploadValidationItem{Name: info.Name(), Size: info.Size()})
			continue
		}
		if err := filepath.Walk(localPath, func(path string, entry os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry == nil || entry.IsDir() {
				return nil
			}
			items = append(items, drive.UploadValidationItem{Name: filepath.Base(path), Size: entry.Size()})
			return nil
		}); err != nil {
			return nil, fmt.Errorf("无法读取待上传文件夹: %w", err)
		}
	}
	return items, nil
}

// ListUploads lists upload jobs.
func (a *App) ListUploads() []model.UploadingUI {
	uploads := a.uploadQueue()
	if uploads == nil {
		return nil
	}
	return uploads.List()
}

// CancelUpload cancels an upload.
func (a *App) CancelUpload(id string) {
	if uploads := a.uploadQueue(); uploads != nil {
		uploads.Cancel(id)
	}
}

// RemoveUpload discards an upload task and its submission receipt. A running
// upload is canceled before the record is deleted.
func (a *App) RemoveUpload(id string) error {
	if uploads := a.uploadQueue(); uploads != nil {
		return uploads.Remove(id)
	}
	return nil
}

// ClearUploads removes finished uploads.
func (a *App) ClearUploads() error {
	if uploads := a.uploadQueue(); uploads != nil {
		return uploads.ClearCompleted()
	}
	return nil
}

// ResumeUpload restarts a paused or failed upload job.
func (a *App) ResumeUpload(id string) error {
	uploads := a.uploadQueue()
	if uploads == nil {
		return errors.New("上传服务未启动")
	}
	return uploads.Resume(id)
}

func (a *App) ResumeUploadReviewed(id string) error {
	uploads := a.uploadQueue()
	if uploads == nil {
		return errors.New("上传服务未启动")
	}
	return uploads.ResumeReviewed(id)
}

// ---- preview ----

// PreviewURL builds a proxied URL for a media file.
func (a *App) PreviewURL(userID, driveID, fileID string) (string, error) {
	mediaProxy := a.previewServer()
	if mediaProxy == nil {
		return "", fmt.Errorf("预览服务未启动")
	}
	u, err := drive.GetDownloadURL(userID, driveID, fileID, 3600)
	if err != nil {
		return "", err
	}
	name := ""
	if f, ferr := drive.GetFile(userID, driveID, fileID); ferr == nil {
		name = f.Name
	}
	return mediaProxy.PlaybackURL(preview.PlaybackSource{
		URL:                 u.URL,
		Headers:             u.Headers,
		RequestAuth:         u.RequestAuth,
		AllowPrivateNetwork: u.AllowPrivateNetwork,
		Filename:            name,
	})
}

func (a *App) CachedPreviewImageURL(userID, driveID string, file model.File) (string, error) {
	return a.cachedPreviewFileURL(userID, driveID, file, "image")
}

func (a *App) CachedPreviewDocumentURL(userID, driveID string, file model.File) (string, error) {
	if file.Size > 64*1024*1024 {
		return "", fmt.Errorf("文档超过缓存大小上限")
	}
	return a.cachedPreviewFileURL(userID, driveID, file, "document")
}

func (a *App) cachedPreviewFileURL(userID, driveID string, file model.File, kind string) (string, error) {
	label := "图片"
	if kind == "document" {
		label = "文档"
	}
	if strings.TrimSpace(file.FileID) == "" || file.IsDir {
		return "", fmt.Errorf("无效的%s文件", label)
	}
	a.stateMu.RLock()
	cache, mediaProxy := a.imageCache, a.preview
	a.stateMu.RUnlock()
	if cache == nil || mediaProxy == nil {
		return "", fmt.Errorf("%s缓存不可用", label)
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%s", kind, userID, driveID, file.FileID, file.Size, file.Time, file.ContentHash)
	if path, ok := cache.Get(key); ok {
		if local := mediaProxy.LocalURL(path); local != "" {
			return local, nil
		}
	}
	source, err := a.PreviewURL(userID, driveID, file.FileID)
	if err != nil {
		return "", err
	}
	defer mediaProxy.ReleaseSessionURL(source)
	path, err := cache.Fetch(context.Background(), key, source)
	if err != nil {
		return "", err
	}
	local := mediaProxy.LocalURL(path)
	if local == "" {
		return "", fmt.Errorf("无法读取%s缓存", label)
	}
	return local, nil
}

// LocalPreviewURL builds a local file URL.
func (a *App) LocalPreviewURL(path string) string {
	mediaProxy := a.previewServer()
	if mediaProxy == nil {
		return ""
	}
	return mediaProxy.LocalURL(path)
}

// MediaProxy returns the internal server base URL.
func (a *App) MediaProxy() string {
	mediaProxy := a.previewServer()
	if mediaProxy == nil {
		return ""
	}
	return mediaProxy.BaseURL()
}

var _ = dlengine.DefaultConcurrency

// Startup is the exported Wails startup hook.
func (a *App) Startup(ctx context.Context) { a.startup(ctx) }

// MigrateFiles copies/moves files across two accounts.
func (a *App) MigrateFiles(srcUser, srcDrive, dstUser, dstDrive, dstParent string, fileIDs []string, move bool) (*migrate.Job, error) {
	if strings.TrimSpace(srcUser) == "" || strings.TrimSpace(srcDrive) == "" ||
		strings.TrimSpace(dstUser) == "" || strings.TrimSpace(dstDrive) == "" {
		return nil, fmt.Errorf("迁移账号信息不完整")
	}
	if len(fileIDs) == 0 {
		return nil, fmt.Errorf("请选择要迁移的文件")
	}
	if err := migrate.ValidateEndpoints(srcUser, srcDrive, dstUser, dstDrive); err != nil {
		return nil, err
	}
	srcCaps := drive.RegistryCaps(drive.ProviderOf(srcUser, srcDrive, ""))
	dstCaps := drive.RegistryCaps(drive.ProviderOf(dstUser, dstDrive, ""))
	if !srcCaps.Download {
		return nil, fmt.Errorf("源网盘不支持下载，无法迁移")
	}
	if move && !srcCaps.RecycleBin && !srcCaps.PermanentDelete {
		return nil, fmt.Errorf("源网盘不支持移除文件，请改用复制")
	}
	if !dstCaps.Upload && len(dstCaps.RapidUploadHashes) == 0 {
		return nil, fmt.Errorf("目标网盘不支持上传，无法迁移")
	}
	if dstParent == "" {
		dstParent = "root"
	}
	ids := append([]string(nil), fileIDs...)
	job := &migrate.Job{
		ID:      "mig-" + fmt.Sprint(time.Now().UnixNano()),
		SrcUser: srcUser, SrcDrive: srcDrive, FileIDs: ids,
		DstUser: dstUser, DstDrive: dstDrive, DstParent: dstParent, Move: move,
		Status: "pending",
	}
	eng := a.migrationEngine()
	if eng == nil {
		return nil, fmt.Errorf("迁移服务未启动")
	}
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	if err := st.SaveMigrateJob(job); err != nil {
		return nil, err
	}
	a.emit("migrate:progress", *job)
	// derive from the app context so migrations are canceled on shutdown
	ctx := a.appContext()
	snapshot := migrate.Snapshot(job)
	go func() {
		if err := eng.Run(ctx, job); err != nil {
			logging.Warn("migrate job finished with error", "job_id", job.ID, "error", err)
		}
	}()
	return snapshot, nil
}

// ListMigrateJobs returns persisted migration jobs, including jobs from a
// previous process which were recovered as canceled during startup.
func (a *App) ListMigrateJobs() []migrate.Job {
	st, err := a.storeOrError()
	if err != nil {
		return nil
	}
	list, err := st.ListMigrateJobs()
	if err != nil {
		return nil
	}
	return list
}

// CancelMigrate cancels an active migration without deleting its history.
func (a *App) CancelMigrate(id string) {
	if eng := a.migrationEngine(); eng != nil {
		eng.Cancel(id)
	}
}

// ResumeMigrate retries only the resources that did not reach a persisted
// completion checkpoint. It deliberately requires an explicit user action:
// jobs interrupted by application shutdown are recovered as canceled rather
// than silently generating network traffic at the next startup.
func (a *App) ResumeMigrate(id string) (*migrate.Job, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("迁移任务 ID 不能为空")
	}
	eng := a.migrationEngine()
	if eng == nil {
		return nil, fmt.Errorf("迁移服务未启动")
	}
	st, err := a.storeOrError()
	if err != nil {
		return nil, err
	}
	jobs, err := st.ListMigrateJobs()
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		if jobs[i].ID != id {
			continue
		}
		job := jobs[i]
		switch job.Status {
		case "canceled", "partial", "failed":
			// These terminal states can safely be retried from their durable
			// per-resource checkpoints.
		case "pending", "running":
			return nil, fmt.Errorf("迁移任务正在运行")
		default:
			return nil, fmt.Errorf("迁移任务状态 %q 不能恢复", job.Status)
		}
		if len(job.FileIDs) == 0 {
			return nil, fmt.Errorf("迁移任务没有可恢复的文件")
		}
		job.Status = "pending"
		job.Message = "准备恢复未完成资源"
		if err := st.SaveMigrateJob(&job); err != nil {
			return nil, err
		}
		a.emit("migrate:progress", job)
		// Derive from the app context so a resumed job is canceled on shutdown.
		ctx := a.appContext()
		snapshot := migrate.Snapshot(&job)
		go func() {
			if err := eng.Run(ctx, &job); err != nil {
				logging.Warn("migrate job resume failed", "job_id", job.ID, "error", err)
			}
		}()
		return snapshot, nil
	}
	return nil, fmt.Errorf("迁移任务不存在")
}

// DeleteMigrateJob removes one migration history record.
func (a *App) DeleteMigrateJob(id string) error {
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	return st.DeleteMigrateJob(id)
}

// ClearMigrateJobs removes all finished migration history records.
func (a *App) ClearMigrateJobs() error {
	st, err := a.storeOrError()
	if err != nil {
		return err
	}
	return st.ClearMigrateJobs()
}

// uploadSessionAdapter bridges store.UploadSession* into the
// drive.UploadSessionStore interface.
type uploadSessionAdapter struct{}

func (uploadSessionAdapter) SaveUploadSession(key string, partNumbers []int) error {
	return store.SaveUploadSession(key, partNumbers)
}

func (uploadSessionAdapter) SaveUploadSessionState(key, sessionID string, partNumbers []int) error {
	return store.SaveUploadSessionState(key, sessionID, partNumbers)
}
func (uploadSessionAdapter) LoadUploadSession(key string) []int {
	return store.LoadUploadSession(key)
}

func (uploadSessionAdapter) LoadUploadSessionState(key string) (string, []int) {
	return store.LoadUploadSessionState(key)
}
func (uploadSessionAdapter) ClearUploadSession(key string) {
	store.ClearUploadSession(key)
}
