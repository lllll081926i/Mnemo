package pan139

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

const pan139GroupSpace = "group"

var errGroupReadOnly = errors.New("移动云盘共享群仅支持浏览和下载")

type groupConfig struct {
	ID   string `json:"id"`
	Root string `json:"root"`
}

func parseGroupConfig(fields map[string]string) (groupConfig, error) {
	group := groupConfig{ID: strings.TrimSpace(fields["group_id"]), Root: strings.TrimSpace(fields["group_root"])}
	if group.Root == "" {
		group.Root = group.ID
	}
	if group.ID == "" && group.Root != "" || strings.ContainsAny(group.ID+group.Root, "/\\:\r\n") || group.ID == "." || group.ID == ".." || group.Root == "." || group.Root == ".." {
		return groupConfig{}, errors.New("请填写有效的共享群 ID 和目录 ID，不要填写链接或路径")
	}
	return group, nil
}

func configuredGroup(c drive.Context) groupConfig {
	var saved struct {
		Group groupConfig `json:"group"`
	}
	if c.Token != nil {
		_ = json.Unmarshal([]byte(c.Token.RefreshToken), &saved)
	}
	return saved.Group
}

// 群目录和文件 ID 可能重复。下载时还需要知道原目录，不能依赖用户当前打开的目录。
type groupRef struct {
	Group  groupConfig
	ID     string
	Path   string
	Folder bool
}

func (g groupConfig) key(id, location string, folder bool) string {
	data, _ := json.Marshal(groupRef{g, id, location, folder})
	return pan139FileID(pan139GroupSpace, base64.RawURLEncoding.EncodeToString(data))
}

func (g groupConfig) parse(id string) (groupRef, error) {
	var ref groupRef
	space, value := pan139SpaceID(id)
	data, err := base64.RawURLEncoding.DecodeString(value)
	if space != pan139GroupSpace || err != nil || json.Unmarshal(data, &ref) != nil || g.ID == "" || ref.Group != g || ref.ID == "" || ref.Path == "" {
		return groupRef{}, errors.New("共享群或挂载目录已变更，请重新打开共享群")
	}
	return ref, nil
}

func (g groupConfig) entry(driveID string) model.File {
	f := driveutil.NewFile(driveID, g.key(g.Root, g.Root, true), RootID, "共享群 "+g.ID+"（只读）", true, 0, 0)
	f.CopyBlocked = true
	return f
}

func (g groupConfig) payload(c drive.Context, values map[string]any) map[string]any {
	values = pan139FamilyPayload(c, values)
	values["cloudID"] = g.ID
	values["groupID"] = g.ID
	return values
}

func (d *Driver) groupPage(ctx context.Context, c drive.Context, parent, marker string) ([]model.File, string, error) {
	g := configuredGroup(c)
	ref, err := g.parse(parent)
	if err != nil {
		return nil, "", err
	}
	if !ref.Folder {
		return nil, "", errors.New("请选择共享群目录")
	}
	start := 1
	if marker != "" {
		start, err = strconv.Atoi(marker)
		if err != nil || start < 1 || start > 1000000 {
			return nil, "", errors.New("共享群分页标记无效")
		}
	}
	raw, err := d.familyPost(ctx, c, "/orchestration/group-rebuild/content/v1.0/queryGroupContentList", g.payload(c, map[string]any{
		"catalogID": ref.ID, "path": ref.Path, "contentSortType": 0, "sortDirection": 1, "startNumber": start, "endNumber": start + 99,
	}))
	if err != nil {
		return nil, "", err
	}
	var resp struct {
		Listing *struct {
			Parent  pan139FlexString    `json:"parentCatalogID"`
			Count   *pan139FlexInt64    `json:"nodeCount"`
			Folders []pan139FamilyEntry `json:"catalogList"`
			Files   []pan139FamilyEntry `json:"contentList"`
		} `json:"getGroupContentResult"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", fmt.Errorf("共享群列表无效：%w", err)
	}
	list := resp.Listing
	if list == nil || list.Count == nil || *list.Count < 0 {
		return nil, "", errors.New("未取得共享群目录信息，请核对群成员权限和目录 ID")
	}
	seen := map[string]bool{}
	var out []model.File
	for i, group := range [][]pan139FamilyEntry{list.Folders, list.Files} {
		for _, entry := range group {
			folder := i == 0
			id, name, location := entry.ContentID.String(), entry.ContentName, list.Parent.String()
			if folder {
				id, name = entry.CatalogID.String(), entry.CatalogName
				if strings.Contains("/"+ref.Path+"/", "/"+id+"/") || strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
					return nil, "", errors.New("共享群返回循环目录，请填写实际根目录 ID")
				}
				location = path.Join(ref.Path, id)
			}
			key := g.key(id, location, folder)
			if id == "" || name == "" || location == "" || seen[key] {
				return nil, "", errors.New("共享群文件位置缺失或标识重复")
			}
			seen[key] = true
			f := driveutil.NewFile(c.DriveID, key, parent, name, folder, int64(entry.ContentSize), parsePan139Time(entry.LastUpdateTime, entry.CreateTime))
			f.CopyBlocked = true
			f.Thumbnail = entry.ThumbnailURL
			out = append(out, f)
		}
	}
	if int64(start-1+len(out)) < int64(*list.Count) {
		if len(out) == 0 {
			return nil, "", errors.New("共享群列表提前返回空页")
		}
		return out, strconv.Itoa(start + len(out)), nil
	}
	return out, "", nil
}

func (d *Driver) groupDownload(ctx context.Context, c drive.Context, fileID string) (string, int64, error) {
	g := configuredGroup(c)
	ref, err := g.parse(fileID)
	if err != nil {
		return "", 0, err
	}
	if ref.Folder {
		return "", 0, errors.New("请选择共享群文件")
	}
	raw, err := d.familyPost(ctx, c, "/orchestration/group-rebuild/groupManage/v1.0/getGroupFileDownLoadURL", g.payload(c, map[string]any{"contentID": ref.ID, "path": ref.Path}))
	if err != nil {
		return "", 0, err
	}
	var result struct {
		URL  string          `json:"downloadURL"`
		Size pan139FlexInt64 `json:"size"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", 0, err
	}
	link, err := url.Parse(result.URL)
	if err != nil || link.Hostname() == "" || link.Scheme != "https" && link.Scheme != "http" {
		return "", 0, errors.New("共享群未返回有效的下载地址")
	}
	return result.URL, int64(result.Size), nil
}
