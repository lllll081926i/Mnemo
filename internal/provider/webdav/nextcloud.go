package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"mnemo-go/internal/model"
)

// 只接受完整的用户文件根。挂载子目录时不开放账号级回收站和分享。
func (c *Client) nextcloudRoot() (*Client, string, error) {
	prefix, user, ok := strings.Cut(strings.TrimSuffix(c.endpointPath(), "/"), "/remote.php/dav/files/")
	if !ok || user == "" || strings.Contains(user, "/") {
		return nil, "", errors.New("未配置 Nextcloud 用户文件根目录")
	}
	root := *c
	base := *c.base
	base.Path = strings.TrimRight(prefix, "/") + "/"
	base.RawPath = ""
	root.base, root.rootPath = &base, "/"
	return &root, user, nil
}

type ncCapabilities struct {
	Version struct {
		Major int `json:"major"`
	} `json:"version"`
	Capabilities struct {
		Files struct {
			Undelete bool `json:"undelete"`
		} `json:"files"`
		Sharing struct {
			Enabled bool `json:"api_enabled"`
			Public  struct {
				Enabled bool `json:"enabled"`
			} `json:"public"`
		} `json:"files_sharing"`
	} `json:"capabilities"`
}

func (root *Client) ocs(ctx context.Context, endpoint string, params url.Values, result any) error {
	method := http.MethodGet
	var body io.Reader
	if params != nil {
		method = http.MethodPost
		body = strings.NewReader(params.Encode())
	}
	req, err := root.newReq(ctx, method, "/ocs/v2.php/"+endpoint, body, map[string]string{
		"OCS-APIRequest": "true", "Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded",
	})
	if err != nil {
		return err
	}
	resp, err := root.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Nextcloud OCS HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		OCS struct {
			Meta struct {
				Status string `json:"status"`
				Code   int    `json:"statuscode"`
			} `json:"meta"`
			Data json.RawMessage `json:"data"`
		} `json:"ocs"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope); err != nil {
		return errors.New("Nextcloud OCS 响应格式无效")
	}
	meta := envelope.OCS.Meta
	if meta.Status != "ok" || (meta.Code != 100 && meta.Code != 200) {
		return fmt.Errorf("Nextcloud OCS 拒绝请求，状态码 %d", meta.Code)
	}
	return json.Unmarshal(envelope.OCS.Data, result)
}

func (root *Client) serviceCapabilities(ctx context.Context) (ncCapabilities, error) {
	var data ncCapabilities
	err := root.ocs(ctx, "cloud/capabilities", nil, &data)
	if err == nil && data.Version.Major == 0 {
		err = errors.New("Nextcloud 未返回服务版本")
	}
	return data, err
}

// ProbeNextcloud 通过只读请求逐项确认服务。普通 WebDAV 不发出扩展请求。
func (c *Client) ProbeNextcloud(ctx context.Context, conn *model.ConnConfig) {
	conn.DAVSearch, conn.DAVTrash, conn.DAVPublicShare = false, false, false
	root, user, err := c.nextcloudRoot()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	data, err := root.serviceCapabilities(ctx)
	if err != nil {
		return
	}
	sharing := data.Capabilities.Sharing
	conn.DAVPublicShare = sharing.Enabled && sharing.Public.Enabled
	if data.Capabilities.Files.Undelete {
		conn.DAVTrash = root.checkTrash(ctx, user) == nil
	}
	_, err = root.searchNextcloud(ctx, user, "mnemo-capability-check", 1)
	conn.DAVSearch = err == nil
}

const trashBody = `<d:propfind xmlns:d="DAV:" xmlns:nc="http://nextcloud.org/ns"><d:prop><d:resourcetype/><d:getcontentlength/><nc:trashbin-filename/><nc:trashbin-original-location/><nc:trashbin-deletion-time/></d:prop></d:propfind>`

func trashRoot(user string) string { return "/remote.php/dav/trashbin/" + user + "/trash" }

func (root *Client) checkTrash(ctx context.Context, user string) error {
	base := trashRoot(user)
	raw, err := root.propfindRaw(ctx, base+"/", "0", trashBody)
	if err != nil {
		return err
	}
	rows, err := parsePropfind(raw)
	if err != nil {
		return err
	}
	for _, row := range rows {
		logical, err := root.logicalPath(row.Href)
		if err == nil && strings.TrimSuffix(logical, "/") == base && row.IsCollection {
			return nil
		}
	}
	return errors.New("无法确认 Nextcloud 回收站目录")
}

func (c *Client) CheckNextcloudTrash(ctx context.Context) error {
	root, user, err := c.nextcloudRoot()
	if err != nil {
		return err
	}
	data, err := root.serviceCapabilities(ctx)
	if err != nil {
		return err
	}
	if !data.Capabilities.Files.Undelete {
		return errors.New("Nextcloud 回收站不可用，已停止操作")
	}
	return root.checkTrash(ctx, user)
}

func (c *Client) NextcloudTrash(ctx context.Context) ([]Entry, error) {
	root, user, err := c.nextcloudRoot()
	if err != nil {
		return nil, err
	}
	base := trashRoot(user)
	raw, err := root.propfindRaw(ctx, base+"/", "1", trashBody)
	if err != nil {
		return nil, err
	}
	rows, err := parsePropfind(raw)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		logical, err := root.logicalPath(row.Href)
		if err != nil {
			return nil, err
		}
		logical = strings.TrimSuffix(logical, "/")
		if logical == base {
			continue
		}
		if path.Dir(logical) != base {
			return nil, errors.New("Nextcloud 回收站返回了其他目录的条目")
		}
		name := row.davValue("trashbin-filename")
		if name == "" {
			name = path.Base(logical)
		}
		size, _ := strconv.ParseInt(row.davValue("getcontentlength"), 10, 64)
		deleted, _ := strconv.ParseInt(row.davValue("trashbin-deletion-time"), 10, 64)
		out = append(out, Entry{Name: name, Path: path.Base(logical), Size: size, IsDir: row.IsCollection, Modified: time.Unix(deleted, 0)})
	}
	return out, nil
}

func (c *Client) RestoreNextcloud(ctx context.Context, entry string) error {
	root, user, err := c.nextcloudRoot()
	if err != nil {
		return err
	}
	if entry == "" || entry == "." || entry == ".." || strings.ContainsAny(entry, "/\\") {
		return errors.New("回收站标识无效")
	}
	destination, err := root.resolve("/remote.php/dav/trashbin/" + user + "/restore/" + entry)
	if err != nil {
		return err
	}
	req, err := root.newReq(ctx, "MOVE", trashRoot(user)+"/"+entry, nil, map[string]string{"Destination": destination, "Overwrite": "F"})
	if err != nil {
		return err
	}
	resp, err := root.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("Nextcloud 未确认恢复，HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) NextcloudSearch(ctx context.Context, keyword string) ([]Entry, error) {
	root, user, err := c.nextcloudRoot()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(keyword) == "" {
		return nil, errors.New("请输入文件名")
	}
	return root.searchNextcloud(ctx, user, keyword, 0)
}

func (root *Client) searchNextcloud(ctx context.Context, user, keyword string, limit int) ([]Entry, error) {
	var body bytes.Buffer
	body.WriteString(`<d:searchrequest xmlns:d="DAV:"><d:basicsearch><d:select><d:prop><d:displayname/><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:select><d:from><d:scope><d:href>`)
	scope := "/files/" + user
	_ = xml.EscapeText(&body, []byte(scope))
	body.WriteString(`</d:href><d:depth>infinity</d:depth></d:scope></d:from><d:where><d:like><d:prop><d:displayname/></d:prop><d:literal>`)
	_ = xml.EscapeText(&body, []byte("%"+keyword+"%"))
	body.WriteString(`</d:literal></d:like></d:where>`)
	if limit > 0 {
		fmt.Fprintf(&body, "<d:limit><d:nresults>%d</d:nresults></d:limit>", limit)
	}
	body.WriteString(`</d:basicsearch></d:searchrequest>`)
	req, err := root.newReq(ctx, "SEARCH", "/remote.php/dav/", &body, map[string]string{"Content-Type": "application/xml; charset=utf-8"})
	if err != nil {
		return nil, err
	}
	resp, err := root.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("Nextcloud SEARCH HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	rows, err := parsePropfind(raw)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		logical, err := root.logicalPath(row.Href)
		if err != nil {
			return nil, err
		}
		logical = strings.TrimPrefix(logical, "/remote.php/dav")
		if !strings.HasPrefix(logical, scope+"/") {
			continue
		}
		id := strings.TrimPrefix(logical, scope)
		name := path.Base(id)
		if !strings.Contains(strings.ToLower(name), strings.ToLower(keyword)) {
			continue
		}
		size, _ := strconv.ParseInt(row.davValue("getcontentlength"), 10, 64)
		modified, _ := parseDAVTime(row.davValue("getlastmodified"))
		out = append(out, Entry{Path: id, Name: name, Size: size, IsDir: row.IsCollection || strings.HasSuffix(id, "/"), Modified: modified})
	}
	return out, nil
}

func (c *Client) ShareNextcloud(ctx context.Context, id, password, expiration string) (string, string, error) {
	root, _, err := c.nextcloudRoot()
	if err != nil {
		return "", "", err
	}
	resource, err := normalizeDAVPath(id)
	if err != nil || resource == "/" {
		return "", "", errors.New("请选择需要分享的文件或子目录")
	}
	data, err := root.serviceCapabilities(ctx)
	if err != nil {
		return "", "", err
	}
	if !data.Capabilities.Sharing.Enabled || !data.Capabilities.Sharing.Public.Enabled {
		return "", "", errors.New("此 Nextcloud 实例未启用公开链接")
	}
	params := url.Values{"path": {resource}, "shareType": {"3"}, "permissions": {"1"}}
	if password != "" {
		params.Set("password", password)
	}
	if expiration != "" {
		exp, err := time.Parse(time.RFC3339, expiration)
		if err != nil || !exp.After(time.Now()) {
			return "", "", errors.New("分享有效期无效")
		}
		params.Set("expireDate", exp.Format(time.DateOnly))
	}
	var receipt struct {
		ID  json.Number `json:"id"`
		URL string      `json:"url"`
	}
	if err = root.ocs(ctx, "apps/files_sharing/api/v1/shares", params, &receipt); err != nil {
		return "", "", err
	}
	link, err := url.Parse(receipt.URL)
	if n, idErr := receipt.ID.Int64(); idErr != nil || n <= 0 || err != nil || !sameOriginOrUpgrade(c.base, link) || link.User != nil || link.Path == "" {
		return "", "", errors.New("Nextcloud 分享回执缺少有效标识或链接，请在服务端核对")
	}
	return receipt.ID.String(), receipt.URL, nil
}
