// Package onedrive implements the OneDrive provider (Microsoft Graph v1.0).
package onedrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
	"mnemo-go/internal/netx"
)

const graphHost = "https://graph.microsoft.com/v1.0"

// RootID is the sentinel root folder id.
const RootID = "onedrive_root"

// Item is a raw Microsoft Graph driveItem.
type Item struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Size                 int64  `json:"size"`
	CreatedDateTime      string `json:"createdDateTime"`
	LastModifiedDateTime string `json:"lastModifiedDateTime"`
	DownloadURL          string `json:"@microsoft.graph.downloadUrl"`
	ContentDownloadURL   string `json:"@content.downloadUrl"`
	ParentReference      *struct {
		ID      string `json:"id"`
		DriveID string `json:"driveId"`
		Path    string `json:"path"`
	} `json:"parentReference"`
	Folder *struct {
		ChildCount int `json:"childCount"`
	} `json:"folder"`
	File *struct {
		MimeType string `json:"mimeType"`
		Hashes   *struct {
			SHA1Hash     string `json:"sha1Hash"`
			QuickXorHash string `json:"quickXorHash"`
		} `json:"hashes"`
	} `json:"file"`
	Image *struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"image"`
	Video *struct {
		Width    int   `json:"width"`
		Height   int   `json:"height"`
		Duration int64 `json:"duration"`
	} `json:"video"`
	Thumbnails []struct {
		Small  *struct{ URL string } `json:"small"`
		Medium *struct{ URL string } `json:"medium"`
		Large  *struct{ URL string } `json:"large"`
	} `json:"thumbnails"`
}

// childrenResp is a paginated listing response.
type childrenResp struct {
	Value    []Item `json:"value"`
	NextLink string `json:"@odata.nextLink"`
}

// client wraps an authenticated Graph session.
type client struct {
	http  *netx.Client
	token string
}

func newClient(token string) *client {
	httpClient := netx.NewClient(60 * time.Second)
	httpClient.HTTP.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		if len(previous) >= 10 || !trustedGraphURL(request.URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &client{http: httpClient, token: token}
}

func (c *client) headers(extra map[string]string) map[string]string {
	h := map[string]string{"Authorization": "Bearer " + c.token}
	for k, v := range extra {
		h[k] = v
	}
	return h
}

// trustedGraphURL guards against malicious pagination/monitor URLs.
func trustedGraphURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && u.Fragment == "" && (u.Port() == "" || u.Port() == "443") && host == "graph.microsoft.com"
}

func trustedMonitorURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" || parsed.Port() != "" && parsed.Port() != "443" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "graph.microsoft.com" || strings.HasSuffix(host, ".sharepoint.com") || strings.HasSuffix(host, ".sharepoint-df.com") || strings.HasSuffix(host, ".1drv.com")
}

func (c *client) getJSON(ctx context.Context, pathOrURL string, out any) error {
	target := pathOrURL
	if strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "//") {
		target = graphHost + pathOrURL
	} else if !trustedGraphURL(target) {
		return errors.New("onedrive: invalid pagination url")
	}
	resp, err := c.http.Do(ctx, http.MethodGet, target, c.headers(nil), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		failure := graphError(body, resp.StatusCode).(*graphAPIError)
		failure.RetryAfter = resp.Header.Get("Retry-After")
		return failure
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (c *client) jsonDo(ctx context.Context, method, path string, body any, out any) error {
	target := graphHost + path
	var reader io.Reader
	if body != nil {
		reader = netx.JSONBody(body)
	}
	resp, err := c.http.Do(ctx, method, target, c.headers(map[string]string{"Content-Type": "application/json"}), reader)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		failure := graphError(data, resp.StatusCode).(*graphAPIError)
		failure.RetryAfter = resp.Header.Get("Retry-After")
		return failure
	}
	if out == nil {
		return nil
	}
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// rawDo performs a request and returns the full response (for copy monitor).
func (c *client) rawDo(ctx context.Context, method, target string, body any, headers map[string]string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = netx.JSONBody(body)
	}
	return c.http.Do(ctx, method, target, c.headers(headers), reader)
}

// graphAPIError preserves Graph's machine-readable error code for callers
// that need a safe retry decision. Its Error text remains concise for logs/UI.
type graphAPIError struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter string
}

func (e *graphAPIError) HTTPStatusCode() int    { return e.StatusCode }
func (e *graphAPIError) HTTPRetryAfter() string { return e.RetryAfter }

func (e *graphAPIError) Error() string {
	if e == nil {
		return "onedrive: request failed"
	}
	msg := "onedrive: http " + fmt.Sprint(e.StatusCode)
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	switch e.StatusCode {
	case 401:
		msg += "；登录已失效，请重新授权"
	case 403:
		msg += "；当前账号或租户未授权此操作，请使用官网或联系管理员"
	case 404:
		msg += "；项目或站点已失效，请在官网核对"
	case 409:
		msg += "；目标名称或原目录存在冲突，请在官网处理"
	case 429:
		msg += "；服务端限流，请稍后重试"
		if e.RetryAfter != "" {
			msg += "（Retry-After: " + e.RetryAfter + "）"
		}
	}
	return msg
}

func graphError(body []byte, status int) error {
	var g struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &g)
	result := &graphAPIError{StatusCode: status}
	if g.Error != nil {
		result.Code = strings.TrimSpace(g.Error.Code)
		result.Message = strings.TrimSpace(g.Error.Message)
	}
	return result
}

// listPath builds the children endpoint with $select/$expand.
func listPath(parentID string) string {
	const selectFields = "$select=id,name,size,file,folder,parentReference,createdDateTime,lastModifiedDateTime,fileSystemInfo,image,video,@microsoft.graph.downloadUrl,@content.downloadUrl"
	if parentID == "" || parentID == RootID {
		return "/me/drive/root/children?" + selectFields + "&$expand=thumbnails"
	}
	return "/me/drive/items/" + url.PathEscape(parentID) + "/children?" + selectFields + "&$expand=thumbnails"
}

// ListPage returns one page of a directory listing.
func (c *client) ListPage(ctx context.Context, parentID, nextLink string) ([]Item, string, error) {
	target := nextLink
	if target == "" {
		target = listPath(parentID)
	}
	var resp childrenResp
	if err := c.getJSON(ctx, target, &resp); err != nil {
		return nil, "", err
	}
	if resp.NextLink != "" && !trustedGraphURL(resp.NextLink) {
		return nil, "", errors.New("onedrive: invalid next link")
	}
	return resp.Value, resp.NextLink, nil
}

// List fetches all pages of a directory.
func (c *client) List(ctx context.Context, parentID string) ([]Item, error) {
	var out []Item
	seen := map[string]bool{}
	next := ""
	for {
		items, link, err := c.ListPage(ctx, parentID, next)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
		if link == "" {
			break
		}
		if seen[link] {
			return nil, errors.New("onedrive: duplicate paging link")
		}
		seen[link] = true
		next = link
	}
	return out, nil
}

// Detail returns one item (or nil).
func (c *client) Detail(ctx context.Context, fileID string) (*Item, error) {
	path := "/me/drive/root?$expand=thumbnails"
	if fileID != "" && fileID != RootID {
		path = "/me/drive/items/" + url.PathEscape(fileID) + "?$expand=thumbnails"
	}
	var item Item
	if err := c.getJSON(ctx, path, &item); err != nil {
		return nil, err
	}
	return &item, nil
}

// Search uses the Graph search endpoint.
func (c *client) Search(ctx context.Context, keyword string) ([]Item, error) {
	var out []Item
	// Graph parses the search argument as an OData string literal. Escape a
	// literal apostrophe first, then escape the complete value as a path
	// segment so spaces remain spaces instead of becoming '+' in the URL path.
	odataKeyword := strings.ReplaceAll(keyword, "'", "''")
	target := "/me/drive/root/search(q='" + url.PathEscape(odataKeyword) + "')"
	seen := map[string]bool{}
	for target != "" {
		if seen[target] {
			break
		}
		seen[target] = true
		var resp childrenResp
		if err := c.getJSON(ctx, target, &resp); err != nil {
			return nil, err
		}
		out = append(out, resp.Value...)
		target = resp.NextLink
		// getJSON validates and accepts both Graph-relative and trusted
		// absolute next links. SharePoint-backed drives may return a host other
		// than graph.microsoft.com, so do not discard those cursors here.
	}
	return out, nil
}

// Mkdir creates a folder (conflictBehavior rename).
func (c *client) Mkdir(ctx context.Context, parentID, name string) (*drive.MkdirResult, error) {
	parent := "root"
	if parentID != "" && parentID != RootID {
		parent = "items/" + url.PathEscape(parentID)
	}
	var item Item
	err := c.jsonDo(ctx, http.MethodPost, "/me/drive/"+parent+"/children", map[string]any{
		"name":                              name,
		"folder":                            map[string]any{},
		"@microsoft.graph.conflictBehavior": "rename",
	}, &item)
	if err != nil {
		return &drive.MkdirResult{Error: err.Error()}, nil
	}
	return &drive.MkdirResult{FileID: item.ID}, nil
}

// Rename patches the name.
func (c *client) Rename(ctx context.Context, fileID, name string) (*Item, error) {
	var item Item
	err := c.jsonDo(ctx, http.MethodPatch, "/me/drive/items/"+url.PathEscape(fileID), map[string]any{"name": name}, &item)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// Delete permanently removes an item (OneDrive trash is not exposed here).
func (c *client) Delete(ctx context.Context, fileID string) error {
	return c.jsonDo(ctx, http.MethodDelete, "/me/drive/items/"+url.PathEscape(fileID), nil, nil)
}

func parentRef(targetParentID string) map[string]any {
	if targetParentID == "" || targetParentID == RootID {
		return map[string]any{"path": "/drive/root:"}
	}
	return map[string]any{"id": targetParentID}
}

// Move patches parentReference.
func (c *client) Move(ctx context.Context, fileID, targetParentID string) error {
	return c.jsonDo(ctx, http.MethodPatch, "/me/drive/items/"+url.PathEscape(fileID),
		map[string]any{"parentReference": parentRef(targetParentID)}, nil)
}

// Copy initiates an async copy and polls the monitor URL until completion.
func (c *client) Copy(ctx context.Context, fileID, targetParentID, name string) error {
	resp, err := c.rawDo(ctx, http.MethodPost,
		graphHost+"/me/drive/items/"+url.PathEscape(fileID)+"/copy",
		map[string]any{"parentReference": parentRef(targetParentID), "name": name},
		map[string]string{"Content-Type": "application/json", "Prefer": "respond-async"})
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return graphError(body, resp.StatusCode)
	}
	if resp.StatusCode != 202 {
		return nil // done synchronously
	}
	monitorURL := resp.Header.Get("Location")
	if monitorURL == "" {
		return errors.New("onedrive: copy monitor url missing")
	}
	if !trustedMonitorURL(monitorURL) {
		return errors.New("onedrive: invalid copy monitor url")
	}
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		status, err := c.pollCopy(ctx, monitorURL)
		if err != nil {
			return err
		}
		if status == "" {
			return nil
		}
	}
	return errors.New("onedrive: copy timeout")
}

func (c *client) pollCopy(ctx context.Context, monitorURL string) (string, error) {
	if !trustedMonitorURL(monitorURL) {
		return "", errors.New("onedrive: invalid copy monitor url")
	}
	var headers map[string]string
	if trustedGraphURL(monitorURL) {
		headers = c.headers(nil)
	}
	monitorClient := *c.http.HTTP
	monitorClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, monitorURL, nil)
	if err != nil {
		return "", err
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	resp, err := monitorClient.Do(request)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == 303 {
		return "", nil
	}
	if resp.StatusCode >= 400 {
		var g struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &g)
		if g.Error != nil {
			return "", errors.New(g.Error.Message)
		}
		return "", fmt.Errorf("onedrive: copy poll http %d", resp.StatusCode)
	}
	var st struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(body, &st) != nil {
		return "", errors.New("onedrive: 复制回执无法解析，完成状态未确认")
	}
	switch strings.ToLower(st.Status) {
	case "completed":
		return "", nil
	case "":
		return "", errors.New("onedrive: 复制回执缺少状态，完成状态未确认")
	case "failed", "deletefailed":
		return "", errors.New("onedrive: copy failed")
	}
	return "running", nil
}

func normalizeOneDriveShareExpiration(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || value == "0" || value == "-1" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t.UTC().Format(time.RFC3339), nil
		}
	}
	return "", errors.New("onedrive: 分享有效期格式无效")
}

// CreateLink creates an anonymous view link (optionally with password/expiration).
func (c *client) CreateLink(ctx context.Context, fileID, expiration, password string) (*model.ShareItem, error) {
	normalizedExp, expErr := normalizeOneDriveShareExpiration(expiration)
	if expErr != nil {
		return nil, expErr
	}
	body := map[string]any{"type": "view", "scope": "anonymous"}
	if password != "" {
		body["password"] = password
	}
	if normalizedExp != "" {
		body["expirationDateTime"] = normalizedExp
	}
	var perm struct {
		ID                 string `json:"id"`
		ExpirationDateTime string `json:"expirationDateTime"`
		Link               *struct {
			Type   string `json:"type"`
			Scope  string `json:"scope"`
			WebURL string `json:"webUrl"`
		} `json:"link"`
	}
	if err := c.jsonDo(ctx, http.MethodPost, "/me/drive/items/"+url.PathEscape(fileID)+"/createLink", body, &perm); err != nil {
		return nil, err
	}
	if perm.Link == nil || perm.Link.WebURL == "" {
		return nil, errors.New("onedrive: no share url returned")
	}
	return &model.ShareItem{
		ShareID:     perm.ID,
		ShareURL:    perm.Link.WebURL,
		SharePolicy: perm.Link.Scope,
		ShareName:   "OneDrive 分享链接",
		Expiration:  perm.ExpirationDateTime,
		SharePwd:    password,
	}, nil
}

// DeletePermission revokes the sharing permission created by CreateLink.
func (c *client) DeletePermission(ctx context.Context, fileID, permissionID string) error {
	fileID = strings.TrimSpace(fileID)
	permissionID = strings.TrimSpace(permissionID)
	if fileID == "" || permissionID == "" {
		return errors.New("onedrive: 文件或分享权限标识为空")
	}
	return c.jsonDo(ctx, http.MethodDelete, "/me/drive/items/"+url.PathEscape(fileID)+"/permissions/"+url.PathEscape(permissionID), nil, nil)
}

// DownloadURL returns the item's download url (or the content endpoint).
func (c *client) DownloadURL(item *Item) string {
	if item.DownloadURL != "" {
		return item.DownloadURL
	}
	if item.ContentDownloadURL != "" {
		return item.ContentDownloadURL
	}
	return graphHost + "/me/drive/items/" + url.PathEscape(item.ID) + "/content"
}

// UploadSessionItem is a createUploadSession response.
type UploadSessionItem struct {
	UploadURL          string `json:"uploadUrl"`
	ExpirationDateTime string `json:"expirationDateTime"`
}

// CreateUploadSession starts a resumable upload session.
func (c *client) CreateUploadSession(ctx context.Context, parentID, name, conflictBehavior string) (*UploadSessionItem, error) {
	parent := "root"
	if parentID != "" && parentID != RootID {
		parent = "items/" + url.PathEscape(parentID)
	}
	var out UploadSessionItem
	if conflictBehavior == "" {
		conflictBehavior = "replace"
	}
	if err := c.jsonDo(ctx, http.MethodPost,
		"/me/drive/"+parent+":/"+url.PathEscape(name)+":/createUploadSession",
		map[string]any{
			"item": map[string]any{
				"@microsoft.graph.conflictBehavior": conflictBehavior,
				"name":                              name,
			},
		}, &out); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.UploadURL) == "" {
		return nil, errors.New("onedrive: upload session url missing")
	}
	return &out, nil
}

// mapItem converts a Graph item to the unified file model.
func mapItem(item *Item, driveID, parentID string) model.File {
	isDir := item.Folder != nil
	name := item.Name
	var mimeType string
	if item.File != nil {
		mimeType = item.File.MimeType
	}
	ext := ""
	if !isDir {
		ext = driveutil.Ext(name)
	}
	timeUnix := int64(0)
	if t := item.LastModifiedDateTime; t != "" {
		if parsed, err := time.Parse(time.RFC3339, t); err == nil {
			timeUnix = parsed.Unix()
		}
	}
	if timeUnix == 0 {
		if parsed, err := time.Parse(time.RFC3339, item.CreatedDateTime); err == nil {
			timeUnix = parsed.Unix()
		}
	}
	size := item.Size
	hash := ""
	hashName := ""
	if item.File != nil && item.File.Hashes != nil {
		if item.File.Hashes.SHA1Hash != "" {
			hash, hashName = item.File.Hashes.SHA1Hash, "sha1"
		} else if item.File.Hashes.QuickXorHash != "" {
			hash, hashName = item.File.Hashes.QuickXorHash, "quickxorhash"
		}
	}
	f := driveutil.NewFile(driveID, item.ID, parentID, name, isDir, size, timeUnix)
	f.MimeType = mimeType
	f.MimeExtension = ext
	f.ContentHash = hash
	f.ContentHashName = hashName
	f.FileCount = 0
	if item.Folder != nil {
		f.FileCount = int64(item.Folder.ChildCount)
	}
	if !isDir && len(item.Thumbnails) > 0 {
		t := item.Thumbnails[0]
		switch {
		case t.Medium != nil:
			f.Thumbnail = t.Medium.URL
		case t.Large != nil:
			f.Thumbnail = t.Large.URL
		case t.Small != nil:
			f.Thumbnail = t.Small.URL
		}
	}
	if item.Image != nil {
		f.MediaWidth, f.MediaHeight = item.Image.Width, item.Image.Height
	}
	if item.Video != nil {
		f.MediaWidth, f.MediaHeight = item.Video.Width, item.Video.Height
		if item.Video.Duration > 0 {
			f.MediaDuration = fmt.Sprint(item.Video.Duration / 1000)
		}
	}
	// description encodes parent/drive/download hints
	parts := []string{}
	if item.ParentReference != nil {
		if item.ParentReference.ID != "" {
			parts = append(parts, "onedrive_parent:"+item.ParentReference.ID)
		}
		if item.ParentReference.Path != "" {
			parts = append(parts, "onedrive_path:"+url.QueryEscape(item.ParentReference.Path))
		}
		if item.ParentReference.DriveID != "" {
			parts = append(parts, "onedrive_drive:"+item.ParentReference.DriveID)
		}
	}
	if item.DownloadURL != "" {
		parts = append(parts, "onedrive_download:"+url.QueryEscape(item.DownloadURL))
	}
	f.Description = strings.Join(parts, ";")
	return f
}

func mapSearchItems(items []Item, driveID string) []model.File {
	out := make([]model.File, 0, len(items))
	for i := range items {
		parentID := RootID
		if ref := items[i].ParentReference; ref != nil && ref.ID != "" {
			parentID = ref.ID
		}
		out = append(out, mapItem(&items[i], driveID, parentID))
	}
	return out
}
