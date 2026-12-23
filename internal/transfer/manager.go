// Package transfer manages download/upload tasks: the segmented download
// manager, the upload queue and cross-drive migration.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mnemo-go/internal/config"
	"mnemo-go/internal/drive"
	"mnemo-go/internal/logging"
	"mnemo-go/internal/model"
	"mnemo-go/internal/store"
	"mnemo-go/internal/transfer/dlengine"
)

// OnTaskEvent is called on every task state/progress change.
type OnTaskEvent func(ev TaskEvent)

// TaskEvent is pushed to the frontend via events.
type TaskEvent struct {
	Kind string             `json:"kind"` // download | upload | offline
	Task model.DownloadTask `json:"task"`
}

// Progress remains live in the UI, but task files only need a crash-recovery
// checkpoint every few seconds. Writing the whole JSON task list for every
// network tick creates unnecessary disk I/O and short-lived allocations.
const transferProgressPersistInterval = 5 * time.Second

type progressPersistState struct {
	status string
	at     time.Time
}

// Manager owns the active download queue.
type Manager struct {
	store              *store.Store
	mu                 sync.Mutex
	targetMu           sync.Mutex
	persistMu          sync.Mutex
	tasks              map[string]*model.DownloadTask
	cancels            map[string]context.CancelFunc
	removed            map[string]bool
	lastPersist        map[string]progressPersistState
	onEvent            OnTaskEvent
	onDownloadBytes    func(userID string, delta int64, limitHit bool)
	dir                string
	dirError           error
	stop               chan struct{}
	ctx                context.Context // root context for all downloads, canceled on Shutdown
	cancel             context.CancelFunc
	maxConcurrent      int
	activeConcurrent   int
	concurrencyChanged chan struct{}
	speedLimiter       *dlengine.SharedLimiter
	shutdownOnce       sync.Once
	workers            sync.WaitGroup
}

// NewManager creates a download manager.
func NewManager(st *store.Store, downloadDir string, onEvent OnTaskEvent) (*Manager, error) {
	maxConc := 3
	keepTasks := true
	settings, settingsErr := st.GetSettings()
	if downloadDir == "" && settingsErr == nil {
		downloadDir = settings.DownloadDir
	}
	downloadDir, dirErr := config.ResolveDownloadDir(downloadDir)
	if dirErr != nil {
		// Keep the app usable so an invalid legacy preference can be repaired.
		// New downloads are rejected until the user selects a valid location.
		logging.Warn("download directory resolution failed", "error", dirErr)
	}
	if settingsErr == nil {
		if settings.MaxConcurrentDownloads > 0 {
			maxConc = settings.MaxConcurrentDownloads
		}
		keepTasks = settings.KeepTasks
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	initialRate := int64(0)
	if settingsErr == nil {
		initialRate = settings.MaxDownloadSpeed
	}
	m := &Manager{
		store:              st,
		tasks:              map[string]*model.DownloadTask{},
		cancels:            map[string]context.CancelFunc{},
		removed:            map[string]bool{},
		lastPersist:        map[string]progressPersistState{},
		onEvent:            onEvent,
		dir:                downloadDir,
		dirError:           dirErr,
		stop:               make(chan struct{}),
		ctx:                rootCtx,
		maxConcurrent:      maxConc,
		concurrencyChanged: make(chan struct{}),
		cancel:             rootCancel,
		speedLimiter:       dlengine.NewSharedLimiter(initialRate),
	}
	if !keepTasks {
		if err := st.ClearDownloadTasks(); err != nil {
			logging.Warn("download task history cleanup failed", "error", err)
		}
	}
	// restore persisted tasks
	m.loadPersisted()
	return m, nil
}

// SetEventSink wires the event callback (used by the app layer).
func (m *Manager) SetEventSink(fn OnTaskEvent) {
	m.mu.Lock()
	m.onEvent = fn
	m.mu.Unlock()
}

// SetDir updates the download directory at runtime. Subsequent downloads use
// the new directory; existing tasks keep their already-assigned LocalPath.
func (m *Manager) SetDir(dir string) error {
	resolved := dir
	if !filepath.IsAbs(resolved) {
		var err error
		resolved, err = config.ResolveDownloadDir(dir)
		if err != nil {
			return err
		}
	}
	resolved = filepath.Clean(resolved)
	m.targetMu.Lock()
	defer m.targetMu.Unlock()
	m.mu.Lock()
	m.dir = resolved
	m.dirError = nil
	m.mu.Unlock()
	return nil
}

// Directory returns the effective location, including any startup resolution
// error, without changing existing tasks or creating filesystem entries.
func (m *Manager) Directory() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dir, m.dirError
}

// SetConcurrency changes the queue limit without replacing a semaphore under
// active work. Existing downloads keep their slot and queued work is woken to
// re-check the new limit, so settings updates cannot temporarily double the
// number of active transfers.
func (m *Manager) SetConcurrency(n int) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxConcurrent = n
	m.notifyConcurrencyLocked()
}

func (m *Manager) acquireSlot(ctx context.Context) error {
	for {
		m.mu.Lock()
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return err
		}
		if m.activeConcurrent < m.maxConcurrent {
			m.activeConcurrent++
			m.mu.Unlock()
			return nil
		}
		changed := m.concurrencyChanged
		m.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (m *Manager) releaseSlot() {
	m.mu.Lock()
	if m.activeConcurrent > 0 {
		m.activeConcurrent--
	}
	m.notifyConcurrencyLocked()
	m.mu.Unlock()
}

func (m *Manager) notifyConcurrencyLocked() {
	close(m.concurrencyChanged)
	m.concurrencyChanged = make(chan struct{})
}

func (m *Manager) loadPersisted() {
	list, err := m.store.ListDownloadTasks()
	if err != nil {
		logging.Warn("download task restore failed", "error", err)
		return
	}
	for i := range list {
		t := list[i]
		safeTask := safeDownloadTask(t)
		safeTask.FolderEntries = t.FolderEntries
		dirty := t.URL != "" || len(t.Headers) > 0 || t.Error != safeTask.Error
		t = safeTask
		if t.Status == "downloading" || t.Status == "queued" {
			t.Status = "paused" // interrupted on exit
			t.Issue = &model.OperationIssue{Code: "APP_RESTARTED", Message: "应用退出中断了任务，请核对断点后手动继续", Action: "manual_resume"}
			dirty = true
		}
		if !t.IsDir && (t.Status == "paused" || t.Status == "failed") && t.UserID != "" {
			resourceID := t.UserID + "\x00" + t.DriveID + "\x00" + t.FileID
			var checkpoint dlengine.Progress
			ok := false
			if base := downloadWorkBase(&t); ownsDownloadWork(filepath.Dir(base), t.ID) {
				checkpoint, ok = dlengine.OwnedCheckpointProgress(base, resourceID)
			}
			if !ok {
				checkpoint, ok = dlengine.OwnedCheckpointProgress(t.LocalPath, resourceID)
			}
			if ok {
				t.Downloaded, t.Size, t.Progress = checkpoint.Downloaded, checkpoint.Total, checkpoint.Percent
				dirty = true
			}
			dirty = dirty || t.Speed != 0 || t.Stage != ""
			t.Speed, t.Stage = 0, ""
		}
		if t.UserID == "" && t.Status != "completed" && t.Status != "canceled" {
			t.Status = "failed"
			t.Error = "直链任务的地址和请求头不会落盘；应用重启后请重新添加任务"
			t.Issue = &model.OperationIssue{Code: "SOURCE_REQUIRED", Message: t.Error, Action: "replace_source"}
			dirty = true
		}
		m.tasks[t.ID] = &t
		if dirty {
			if err := m.store.SaveDownloadTask(&t); err != nil {
				logging.Warn("download task security migration failed", "task_id", t.ID, "error", err)
			}
		}
	}
}

// List returns all tasks (active + persisted).
func (m *Manager) List() []model.DownloadTask {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.DownloadTask, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, safeDownloadTask(*t))
	}
	return out
}

func (m *Manager) get(id string) (*model.DownloadTask, bool) {
	m.mu.Lock()
	t, ok := m.tasks[id]
	m.mu.Unlock()
	return t, ok
}

func (m *Manager) update(t *model.DownloadTask) {
	if t == nil {
		return
	}
	if t.IsDir {
		m.persistMu.Lock()
	}
	m.mu.Lock()
	if m.removed[t.ID] {
		m.mu.Unlock()
		if t.IsDir {
			m.persistMu.Unlock()
		}
		return
	}
	m.tasks[t.ID] = t
	snapshot := *t
	shouldPersist := m.shouldPersistLocked(snapshot)
	if shouldPersist && t.IsDir {
		snapshot.FolderEntries = append([]model.DownloadEntry(nil), t.FolderEntries...)
	}
	event := m.onEvent
	m.mu.Unlock()
	if shouldPersist {
		// Store methods read-modify-write one JSON file. Serialize the whole
		// operation so concurrent task progress cannot lose another task's update.
		if !t.IsDir {
			m.persistMu.Lock()
		}
		m.mu.Lock()
		current := !m.removed[t.ID] && m.tasks[t.ID] == t
		m.mu.Unlock()
		if current {
			persisted := safeDownloadTask(snapshot)
			persisted.FolderEntries = snapshot.FolderEntries
			if err := m.store.SaveDownloadTask(&persisted); err != nil {
				logging.Warn("download task persistence failed", "task_id", snapshot.ID, "status", snapshot.Status, "error", err)
			}
		}
		if !t.IsDir {
			m.persistMu.Unlock()
		}
		if !current {
			if t.IsDir {
				m.persistMu.Unlock()
			}
			return
		}
	}
	if t.IsDir {
		m.persistMu.Unlock()
	}
	if event != nil {
		event(TaskEvent{Kind: "download", Task: safeDownloadTask(snapshot)})
	}
}

func safeDownloadTask(task model.DownloadTask) model.DownloadTask {
	task.FolderEntries = nil
	task.URL = ""
	task.Headers = nil
	task.Error = logging.RedactText(task.Error)
	return task
}

func rememberDownloadSource(task *model.DownloadTask) {
	if task.SourcePath != "" && task.FileID != "" && task.UserID != "" && task.DriveID != "" {
		file, _ := drive.CachedFile(task.UserID, task.DriveID, task.FileID)
		file.FileID = task.FileID
		file.Path = task.SourcePath
		drive.RememberFile(task.UserID, task.DriveID, file)
	}
}

// addDownloadTask atomically assigns a collision-free final path and publishes
// the task. Serializing assignment through targetMu prevents two concurrent
// enqueue calls from selecting the same .part/.state/final file set.
func (m *Manager) addDownloadTask(t *model.DownloadTask, requestedName string) error {
	m.targetMu.Lock()
	defer m.targetMu.Unlock()
	dir, err := m.Directory()
	if err != nil {
		return err
	}
	if err := config.EnsureDownloadDir(dir); err != nil {
		return err
	}
	m.mu.Lock()
	t.LocalPath = m.nextDownloadPathLocked(safeName(requestedName))
	m.mu.Unlock()
	m.update(t)
	return nil
}

// nextDownloadPathLocked must be called with m.mu held.
func (m *Manager) nextDownloadPathLocked(fileName string) string {
	for index := 0; ; index++ {
		candidateName := fileName
		if index > 0 {
			candidateName = numberedDownloadName(fileName, index)
		}
		candidate := filepath.Join(m.dir, candidateName)
		if !m.downloadPathOccupiedLocked(candidate) {
			return candidate
		}
	}
}

func (m *Manager) downloadPathOccupiedLocked(candidate string) bool {
	for _, task := range m.tasks {
		if task != nil && sameDownloadPath(task.LocalPath, candidate) {
			return true
		}
	}
	for _, path := range []string{candidate, candidate + ".part", candidate + ".state.json"} {
		if _, err := os.Lstat(path); err == nil || !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

func sameDownloadPath(left, right string) bool {
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}

func numberedDownloadName(fileName string, index int) string {
	ext := filepath.Ext(fileName)
	stem := strings.TrimSuffix(fileName, ext)
	if stem == "" {
		stem = fileName
		ext = ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, index, ext)
}

func (m *Manager) shouldPersistLocked(task model.DownloadTask) bool {
	now := time.Now()
	previous, ok := m.lastPersist[task.ID]
	terminal := task.Status == "completed" || task.Status == "failed" || task.Status == "canceled" || task.Status == "paused"
	if !ok || previous.status != task.Status || terminal || now.Sub(previous.at) >= transferProgressPersistInterval {
		m.lastPersist[task.ID] = progressPersistState{status: task.Status, at: now}
		return true
	}
	return false
}

// AddDownload enqueues a download from a drive file.
func (m *Manager) AddDownload(userID, driveID string, f model.File) (*model.DownloadTask, error) {
	if f.IsDir {
		task, _, err := m.AddDownloadFolder(userID, driveID, f, false)
		return task, err
	}
	provider := drive.ProviderOf(userID, driveID, "")
	// Keep the exact list-row snapshot available until the provider resolves
	// its authenticated URL. Some providers need metadata that is not present
	// in a later detail response.
	drive.RememberFile(userID, driveID, f)
	t := &model.DownloadTask{
		ContentHash: f.ContentHash, ContentHashName: f.ContentHashName,
		ID:         newID("dl"),
		UserID:     userID,
		DriveID:    driveID,
		Provider:   provider,
		FileID:     f.FileID,
		SourcePath: f.Path,
		Name:       f.Name,
		Size:       f.Size,
		Status:     "queued",
		Created:    time.Now().Unix(),
		Updated:    time.Now().Unix(),
	}
	if err := m.addDownloadTask(t, f.Name); err != nil {
		return nil, err
	}
	m.mu.Lock()
	result := safeDownloadTask(*t)
	m.mu.Unlock()
	m.startDownload(t)
	return &result, nil
}

// AddDownloadURL enqueues a download from a direct URL.
func (m *Manager) AddDownloadURL(name, url string, headers map[string]string) (*model.DownloadTask, error) {
	storedHeaders := make(map[string]string, len(headers))
	for key, value := range headers {
		if strings.TrimSpace(key) != "" && strings.TrimSpace(value) != "" {
			storedHeaders[key] = value
		}
	}
	t := &model.DownloadTask{
		ID:      newID("dl"),
		Name:    name,
		URL:     url,
		Status:  "queued",
		Headers: storedHeaders,
		Created: time.Now().Unix(),
		Updated: time.Now().Unix(),
	}
	if err := m.addDownloadTask(t, name); err != nil {
		return nil, err
	}
	m.mu.Lock()
	result := safeDownloadTask(*t)
	m.mu.Unlock()
	m.startDownload(t)
	return &result, nil
}

func (m *Manager) startDownload(task *model.DownloadTask) {
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.workers.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.workers.Done()
		m.runDownload(task)
	}()
}

func (m *Manager) runDownload(t *model.DownloadTask) {
	if t.IsDir {
		m.runFolderDownload(t)
		return
	}
	if t.GroupID != "" {
		defer m.refreshFolderSummary(t.GroupID)
	}
	started := time.Now()
	logging.Info("download worker started", "task_id", t.ID, "name", t.Name)
	// wait for a concurrency slot before doing any work
	if err := m.acquireSlot(m.ctx); err != nil {
		// app shutting down before the task could start
		m.mu.Lock()
		shouldPause := !m.removed[t.ID] && m.tasks[t.ID] == t
		if shouldPause {
			t.Status = "paused"
			t.Updated = time.Now().Unix()
		}
		m.mu.Unlock()
		if shouldPause {
			m.update(t)
		}
		logging.Debug("download worker paused before start", "task_id", t.ID, "reason", err)
		return
	}
	defer m.releaseSlot()

	m.mu.Lock()
	if m.removed[t.ID] || m.tasks[t.ID] != t || t.Status != "queued" || m.ctx.Err() != nil {
		m.mu.Unlock()
		logging.Debug("download worker skipped", "task_id", t.ID, "reason", "task no longer queued")
		return
	}
	if t.GroupID != "" {
		if err := validateFolderChild(t, m.tasks[t.GroupID]); err != nil {
			t.Status, t.Error = "failed", err.Error()
			m.mu.Unlock()
			m.update(t)
			return
		}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.cancels[t.ID] = cancel
	t.Status = "downloading"
	t.Issue = nil
	t.Stage = ""
	t.Updated = time.Now().Unix()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.cancels, t.ID)
		removed := m.removed[t.ID]
		cleanup := removed || t.Status == "canceled" || t.Status == "completed"
		if removed {
			delete(m.removed, t.ID)
		}
		m.mu.Unlock()
		if cleanup {
			removeDownloadTemp(t)
		}
	}()

	m.update(t)

	url := t.URL
	headers := t.Headers
	var requestAuth model.RequestAuthenticator
	s, settingsErr := m.store.GetSettings()
	if settingsErr != nil {
		m.mu.Lock()
		if !m.removed[t.ID] && t.Status == "downloading" {
			t.Status = "failed"
			t.Error = "读取下载设置失败: " + settingsErr.Error()
			t.Issue = drive.DescribeOperationError(settingsErr)
			t.Updated = time.Now().Unix()
		}
		m.mu.Unlock()
		m.update(t)
		return
	}
	opts := dlengine.Options{Concurrency: concurrencyFromSettings(s)}
	m.mu.Lock()
	t.Verification = "size"
	if s.VerifyDownloadHash && dlengine.ValidContentHash(t.ContentHashName, t.ContentHash) {
		opts.ExpectedHash, opts.HashAlgorithm = t.ContentHash, t.ContentHashName
		t.Verification = "pending"
	}
	m.mu.Unlock()
	var lastVerifyEmit time.Time
	lastVerifyPct := -1
	opts.OnVerification = func(done, total int64) {
		pct := 100
		if total > 0 {
			pct = int(done * 100 / total)
		}
		now := time.Now()
		if pct != 100 && pct == lastVerifyPct && now.Sub(lastVerifyEmit) < 250*time.Millisecond {
			return
		}
		if pct != 100 && lastVerifyPct >= 0 && now.Sub(lastVerifyEmit) < 250*time.Millisecond {
			return
		}
		lastVerifyEmit = now
		lastVerifyPct = pct
		m.mu.Lock()
		t.Stage = "verifying"
		t.Speed = 0
		t.StageProgress = pct
		m.mu.Unlock()
		m.update(t)
	}
	if t.UserID != "" && t.DriveID != "" && t.FileID != "" {
		opts.ResourceID = t.UserID + "\x00" + t.DriveID + "\x00" + t.FileID
	}
	if s.MaxDownloadSpeed > 0 {
		opts.MaxSpeed = 0
		m.speedLimiter.SetRate(s.MaxDownloadSpeed)
	} else {
		m.speedLimiter.SetRate(0)
	}
	opts.Limiter = m.speedLimiter
	if t.UserID != "" {
		m.mu.Lock()
		t.Stage = "resolving"
		m.mu.Unlock()
		m.update(t)
		rememberDownloadSource(t)
		u, err := drive.GetDownloadURLContext(ctx, t.UserID, t.DriveID, t.FileID, 14400)
		if err != nil {
			m.mu.Lock()
			if !m.removed[t.ID] && t.Status != "canceled" && t.Status != "paused" {
				t.Status = "failed"
				t.Error = err.Error()
				t.Issue = drive.DescribeOperationError(err)
			}
			t.Updated = time.Now().Unix()
			m.mu.Unlock()
			m.update(t)
			logging.Warn("download URL resolution failed", "task_id", t.ID, "error", err)
			return
		}
		if u == nil {
			m.mu.Lock()
			if !m.removed[t.ID] && t.Status != "canceled" && t.Status != "paused" {
				t.Status = "failed"
				t.Error = "下载地址为空"
			}
			t.Updated = time.Now().Unix()
			m.mu.Unlock()
			m.update(t)
			logging.Warn("download URL resolution returned empty result", "task_id", t.ID)
			return
		}
		url = u.URL
		headers = u.Headers
		requestAuth = u.RequestAuth
		m.mu.Lock()
		if t.Size == 0 {
			t.Size = u.Size
		}
		m.mu.Unlock()
		applyDownloadPolicy(&opts, s, u)
	}
	if url == "" {
		m.mu.Lock()
		if !m.removed[t.ID] && t.Status != "canceled" && t.Status != "paused" {
			t.Status = "failed"
			t.Error = "无法获取下载地址"
		}
		t.Updated = time.Now().Unix()
		m.mu.Unlock()
		m.update(t)
		logging.Warn("download URL missing", "task_id", t.ID)
		return
	}

	m.mu.Lock()
	if t.Status == "canceled" || t.Status == "paused" || m.removed[t.ID] {
		m.mu.Unlock()
		return
	}
	t.URL = url
	t.Stage = "connecting"
	t.Updated = time.Now().Unix()
	opts.ExpectedSize = t.Size
	m.mu.Unlock()
	opts.Headers = headers
	opts.RequestAuth = requestAuth
	m.update(t)
	logging.Info("download started", "task_id", t.ID)

	m.mu.Lock()
	lastAccounted := t.Downloaded
	m.mu.Unlock()
	var pendingReport int64
	progress := func(p dlengine.Progress) {
		m.mu.Lock()
		if p.Downloaded > lastAccounted {
			pendingReport += p.Downloaded - lastAccounted
			lastAccounted = p.Downloaded
		}
		var flushDelta int64
		if pendingReport >= 32<<20 {
			flushDelta = pendingReport
			pendingReport = 0
		}
		t.Stage = ""
		t.Downloaded = p.Downloaded
		if p.Total > 0 {
			t.Size = p.Total
		}
		t.Speed = p.Speed
		t.Progress = p.Percent
		t.Updated = time.Now().Unix()
		m.mu.Unlock()
		if flushDelta > 0 {
			m.reportDownloadBytes(t.UserID, flushDelta, false)
		}
		m.update(t)
	}
	opts.WorkBase = downloadWorkBase(t)
	err := m.prepareDownloadWork(t, opts.ResourceID)
	if err == nil {
		err = dlengine.Download(ctx, opts, url, t.LocalPath, progress)
	}
	// Signed URLs from provider APIs can expire while a long download is
	// running. Re-resolve once for account-backed tasks and reuse the .part
	// file; direct URL tasks have no provider context and remain unchanged.
	if err != nil && t.UserID != "" && isExpiredDownloadError(err) && ctx.Err() == nil {
		logging.Warn("download link refresh started", "task_id", t.ID, "error", err)
		m.mu.Lock()
		t.Stage = "resolving"
		m.mu.Unlock()
		m.update(t)
		rememberDownloadSource(t)
		fresh, refreshErr := drive.GetDownloadURLContext(ctx, t.UserID, t.DriveID, t.FileID, 14400)
		if refreshErr == nil && fresh != nil && fresh.URL != "" {
			url = fresh.URL
			applyDownloadPolicy(&opts, s, fresh)
			m.mu.Lock()
			t.URL = url
			t.Stage = "connecting"
			if fresh.Size > 0 {
				t.Size = fresh.Size
			}
			opts.ExpectedSize = t.Size
			m.mu.Unlock()
			m.update(t)
			err = dlengine.Download(ctx, opts, url, t.LocalPath, progress)
		} else {
			if refreshErr == nil {
				refreshErr = errors.New("网盘重新获取下载地址未返回有效链接")
			}
			logging.Warn("download link refresh failed", "task_id", t.ID, "error", refreshErr)
			err = errors.Join(err, refreshErr)
		}
	}

	m.mu.Lock()
	removed := m.removed[t.ID]
	hashMismatch := errors.Is(err, dlengine.ErrHashMismatch)
	if hashMismatch {
		t.Verification = "failed"
		// The part file holds a complete but wrong payload. Dropping it with
		// the checkpoint keeps the row honest: a retry must start from zero.
		t.Downloaded, t.Progress = 0, 0
	} else if err == nil && opts.ExpectedHash != "" {
		t.Verification = "hash:" + strings.ToLower(opts.HashAlgorithm)
	}
	if err != nil {
		if t.Status == "canceled" {
			// Cancel has already set the terminal state.
		} else if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			// user paused or canceled
			if t.Status != "canceled" && !removed {
				t.Status = "paused"
			}
		} else if !removed {
			t.Status = "failed"
			t.Error = err.Error()
			t.Issue = drive.DescribeOperationError(err)
			if errors.Is(err, dlengine.ErrHashMismatch) {
				t.Issue = &model.OperationIssue{Code: "INTEGRITY_MISMATCH", Message: "下载内容校验失败，未覆盖最终文件，请核对来源后重新下载", Action: "check_source"}
			}
		}
	} else {
		if !removed && t.Status != "canceled" && t.Status != "paused" {
			t.Issue = nil
			t.Status = "completed"
			if t.Size <= 0 && t.Downloaded > 0 {
				t.Size = t.Downloaded
			}
			t.Downloaded = t.Size
			t.Progress = 100
		}
	}
	t.Updated = time.Now().Unix()
	t.Stage = ""
	status, failure := t.Status, t.Error
	downloaded, total := t.Downloaded, t.Size
	m.mu.Unlock()
	if hashMismatch && !removed {
		removeDownloadTemp(t)
	}
	m.mu.Lock()
	if status == "completed" && downloaded > lastAccounted {
		pendingReport += downloaded - lastAccounted
		lastAccounted = downloaded
	}
	finalDelta := pendingReport
	pendingReport = 0
	m.mu.Unlock()
	if finalDelta > 0 || (status == "failed" && isDailyDownloadLimitError(err)) {
		m.reportDownloadBytes(t.UserID, finalDelta, status == "failed" && isDailyDownloadLimitError(err))
	}
	m.update(t)
	if status == "failed" {
		logging.Warn("download worker failed", "task_id", t.ID, "stage", "transferring", "error", failure, "downloaded", downloaded, "total", total, "configured_connections", opts.Concurrency, "duration", logging.Duration(started))
	}
	logging.Info("download worker finished", "task_id", t.ID, "status", status, "error_present", failure != "", "duration", logging.Duration(started))
}

func (m *Manager) refreshFolderSummary(groupID string) {
	m.mu.Lock()
	parent := m.tasks[groupID]
	if parent == nil || parent.Status != "failed" {
		m.mu.Unlock()
		return
	}
	completed, failed := 0, 0
	var downloaded int64
	for _, child := range m.tasks {
		if child.GroupID != groupID {
			continue
		}
		downloaded += child.Downloaded
		if child.Status == "completed" {
			completed++
		} else if child.Status == "failed" || child.Status == "canceled" {
			failed++
		}
	}
	parent.CompletedFiles, parent.FailedFiles, parent.Downloaded = completed, failed, downloaded
	if completed == parent.TotalFiles {
		parent.Status, parent.Progress, parent.Error = "completed", 100, ""
	} else {
		parent.Error = fmt.Sprintf("%d 个文件未完成，继续可重试", parent.TotalFiles-completed)
	}
	parent.Updated = time.Now().Unix()
	m.mu.Unlock()
	m.update(parent)
}

func isExpiredDownloadError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 401") || strings.Contains(msg, "http 403") ||
		strings.Contains(msg, "range http 401") || strings.Contains(msg, "range http 403")
}

// Pause marks a task paused and cancels active download immediately.
func (m *Manager) Pause(id string) {
	defer m.controlFolderChildren(id, "pause")
	m.mu.Lock()
	if cancel, ok := m.cancels[id]; ok {
		cancel()
	}
	t, ok := m.tasks[id]
	if ok && (t.Status == "downloading" || t.Status == "queued") {
		t.Status = "paused"
		t.Issue = &model.OperationIssue{Code: "USER_PAUSED", Message: "任务由用户暂停，需要手动继续", Action: "manual_resume"}
		t.Updated = time.Now().Unix()
		m.mu.Unlock()
		m.update(t)
		return
	}
	m.mu.Unlock()
}

// Resume re-queues a paused task.
func (m *Manager) Resume(id string) {
	m.mu.Lock()
	t, ok := m.tasks[id]
	_, active := m.cancels[id]
	if ok && !active && (t.Status == "paused" || t.Status == "failed") {
		t.Status = "queued"
		t.Error = ""
		t.Issue = nil
		t.Updated = time.Now().Unix()
		m.mu.Unlock()
		m.update(t)
		m.startDownload(t)
		return
	}
	m.mu.Unlock()
}

// Cancel stops and removes a task.
func (m *Manager) Cancel(id string) {
	defer m.controlFolderChildren(id, "cancel")
	m.mu.Lock()
	_, active := m.cancels[id]
	if cancel, ok := m.cancels[id]; ok {
		cancel()
	}
	t, ok := m.tasks[id]
	if ok {
		t.Status = "canceled"
		t.Updated = time.Now().Unix()
		m.mu.Unlock()
		m.update(t)
		if !active {
			removeDownloadTemp(t)
		}
		return
	}
	m.mu.Unlock()
}

// Remove 保留文件夹的完整任务清单，避免恢复时重复下载已移除的文件。
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	t := m.tasks[id]
	grouped := t != nil && t.GroupID != "" && m.tasks[t.GroupID] != nil
	m.mu.Unlock()
	if grouped {
		return errors.New("请移除整组文件夹下载，不能单独移除子任务")
	}
	m.controlFolderChildren(id, "remove")
	return m.removeTask(id)
}

func (m *Manager) removeTask(id string) error {
	m.persistMu.Lock()
	m.mu.Lock()
	m.removed[id] = true
	delete(m.lastPersist, id)
	if cancel, ok := m.cancels[id]; ok {
		cancel()
	}
	t, ok := m.tasks[id]
	_, active := m.cancels[id]
	delete(m.tasks, id)
	// A waiting task cannot revive itself once it has been removed from tasks.
	// Keep the tombstone only for an actively running task, whose progress
	// callback may still be in flight until runDownload exits.
	if !active {
		delete(m.removed, id)
	}
	m.mu.Unlock()
	err := m.store.DeleteDownloadTask(id)
	if err != nil {
		logging.Warn("download task removal persistence failed", "task_id", id, "error", err)
	}
	m.persistMu.Unlock()
	if ok && !active && t.Status != "completed" {
		removeDownloadTemp(t)
	}
	if m.onEvent != nil {
		m.onEvent(TaskEvent{Kind: "download", Task: model.DownloadTask{ID: id, Status: "removed"}})
	}
	return err
}

// Prioritize 只调度独立任务，返回实际暂停数量。负数表示本次没有执行。
func (m *Manager) Prioritize(id string) int {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil || t.IsDir || t.GroupID != "" || t.Status == "completed" || m.ctx.Err() != nil || (m.cancels[id] != nil && t.Status != "downloading") {
		m.mu.Unlock()
		return -1
	}
	var paused []*model.DownloadTask
	for oid, o := range m.tasks {
		if o.IsDir || o.GroupID != "" {
			continue
		}
		if oid != id && (o.Status == "downloading" || o.Status == "queued") {
			if cancel, ok := m.cancels[oid]; ok {
				cancel()
			}
			o.Status = "paused"
			o.Updated = time.Now().Unix()
			paused = append(paused, o)
		}
	}
	start := false
	if _, active := m.cancels[id]; !active && (t.Status == "paused" || t.Status == "failed" || t.Status == "canceled") {
		t.Status = "queued"
		t.Error = ""
		t.Issue = nil
		t.Updated = time.Now().Unix()
		start = true
	}
	m.mu.Unlock()
	for _, p := range paused {
		m.update(p)
	}
	m.update(t)
	if start {
		m.startDownload(t)
	}
	return len(paused)
}

// SetDownloadBytesRecorder registers a callback invoked with incremental downloaded
// byte counts (and whether the provider rejected the download for daily traffic limit).
func (m *Manager) SetDownloadBytesRecorder(fn func(userID string, delta int64, limitHit bool)) {
	m.mu.Lock()
	m.onDownloadBytes = fn
	m.mu.Unlock()
}

func (m *Manager) reportDownloadBytes(userID string, delta int64, limitHit bool) {
	if userID == "" || (delta <= 0 && !limitHit) {
		return
	}
	m.mu.Lock()
	fn := m.onDownloadBytes
	m.mu.Unlock()
	if fn != nil {
		fn(userID, delta, limitHit)
	}
}

func isDailyDownloadLimitError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "daily_download_limit") ||
		strings.Contains(lower, "daily download") ||
		strings.Contains(lower, "download_limit") ||
		strings.Contains(lower, "download_quota") ||
		strings.Contains(lower, "traffic_limit") ||
		strings.Contains(lower, "need_more_quota") ||
		strings.Contains(lower, "今日下载流量") ||
		strings.Contains(lower, "下载流量已达上限")
}

// ClearCompleted removes completed download tasks only; failed/canceled tasks remain for manual retry.
func (m *Manager) ClearCompleted() {
	m.persistMu.Lock()
	m.mu.Lock()
	finishedParents := make(map[string]bool)
	var removeIDs []string
	for id, task := range m.tasks {
		if task.GroupID == "" && task.Status == "completed" {
			finishedParents[id] = true
			removeIDs = append(removeIDs, id)
		}
	}
	if len(removeIDs) == 0 {
		m.mu.Unlock()
		m.persistMu.Unlock()
		return
	}
	for id, task := range m.tasks {
		if task.GroupID != "" && finishedParents[task.GroupID] {
			removeIDs = append(removeIDs, id)
		}
	}
	for _, id := range removeIDs {
		if cancel, ok := m.cancels[id]; ok {
			cancel()
		}
		_, active := m.cancels[id]
		delete(m.tasks, id)
		delete(m.lastPersist, id)
		if active {
			m.removed[id] = true
		} else {
			delete(m.removed, id)
		}
	}
	m.mu.Unlock()
	if err := m.store.DeleteDownloadTasks(removeIDs); err != nil {
		logging.Warn("batch download task removal persistence failed", "count", len(removeIDs), "error", err)
	}
	m.persistMu.Unlock()
	if m.onEvent != nil {
		for _, id := range removeIDs {
			m.onEvent(TaskEvent{Kind: "download", Task: model.DownloadTask{ID: id, Status: "removed"}})
		}
	}
}

// Shutdown stops background work.
func (m *Manager) Shutdown() {
	m.shutdownOnce.Do(func() {
		// cancel the root context so goroutines waiting for a slot or in flight
		// unblock immediately, in addition to any in-flight task contexts.
		m.mu.Lock()
		if m.cancel != nil {
			m.cancel()
		}
		for _, c := range m.cancels {
			c()
		}
		m.mu.Unlock()
		close(m.stop)
		m.workers.Wait()
	})
}

func newID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), time.Now().UnixMilli()%1000)
}

func safeName(name string) string {
	if name == "" {
		return "download"
	}
	out := []rune{}
	for _, r := range name {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			continue
		default:
			out = append(out, r)
		}
	}
	res := strings.TrimRight(string(out), " .")
	if res == "" || res == "." || res == ".." {
		return "download"
	}
	// Keep names valid on Windows even when the same download is later moved
	// between platforms. Device names remain reserved with an extension.
	stem := res
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "_" + res
	}
	return res
}
