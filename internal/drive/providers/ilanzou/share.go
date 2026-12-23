package ilanzou

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/drive/driveutil"
	"mnemo-go/internal/model"
)

var sharePassword = regexp.MustCompile("^[a-zA-Z0-9]{4}$")

func shareTerm(value string) (int, error) {
	if value == "" || value == "0" {
		return 0, nil
	}
	days, err := strconv.Atoi(value)
	if err != nil {
		end, err := time.Parse(time.RFC3339, value)
		if err != nil || !end.After(time.Now()) {
			return 0, errors.New("蓝奏优享分享期限无效")
		}
		days = int((time.Until(end) + 24*time.Hour - 1) / (24 * time.Hour))
	}
	switch days {
	case 1, 7, 30:
		return days, nil
	}
	return 0, errors.New("蓝奏优享支持永久、1 天、7 天或 30 天分享")
}

func shareObjects(p drive.ShareParams) (string, string, error) {
	if len(p.FileIDs) == 0 || len(p.FileRefs) != len(p.FileIDs) {
		return "", "", errors.New("请重新选择要分享的文件或文件夹")
	}
	var files, folders []string
	seen := map[string]bool{}
	for i, ref := range p.FileRefs {
		id, err := strconv.ParseInt(ref.ID, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != ref.ID || ref.IsDir == nil || p.FileIDs[i] != ref.ID || seen[ref.ID] {
			return "", "", errors.New("蓝奏优享分享对象标识或类型不明确")
		}
		seen[ref.ID] = true
		if *ref.IsDir {
			folders = append(folders, ref.ID)
		} else {
			files = append(files, ref.ID)
		}
	}
	return strings.Join(files, ","), strings.Join(folders, ","), nil
}

// 只用完整的分享链接定位服务端记录。文件 ID、名称和链接末段均不能替代分享 ID。
func (d *Driver) findShare(ctx context.Context, c drive.Context, link string) (map[string]any, error) {
	for page := 1; page <= 100; page++ {
		data, _, err := d.request(ctx, c, "/record/share/list", requestOptions{query: map[string]string{"offset": strconv.Itoa(page), "limit": "60"}})
		if err != nil {
			return nil, err
		}
		if nested := mapVal(data, "data"); data["list"] == nil && nested != nil {
			data = nested
		}
		entries, ok := data["list"].([]any)
		if !ok {
			return nil, errors.New("蓝奏优享分享列表缺失")
		}
		for _, record := range entries {
			item, ok := record.(map[string]any)
			if !ok || strOf(item["shareUrl"]) == "" || numOf(item["shareId"]) <= 0 {
				return nil, errors.New("蓝奏优享分享记录缺少链接或标识")
			}
			if strOf(item["shareUrl"]) == link {
				return item, nil
			}
		}
		pages := numOf(data["totalPage"])
		if pages > 0 && int64(page) >= pages || pages == 0 && len(entries) < 60 {
			return nil, nil
		}
		if len(entries) == 0 {
			return nil, errors.New("蓝奏优享分享列表提前返回空页")
		}
	}
	return nil, errors.New("蓝奏优享分享列表超过 100 页，请在官网核对")
}

func (d *Driver) CreateShare(ctx context.Context, c drive.Context, p drive.ShareParams) (*model.ShareItem, error) {
	files, folders, err := shareObjects(p)
	if err != nil {
		return nil, err
	}
	term, err := shareTerm(p.Expiration)
	if err != nil {
		return nil, err
	}
	if p.Password != "" && !sharePassword.MatchString(p.Password) {
		return nil, errors.New("蓝奏优享提取码需要 4 位字母或数字")
	}
	data, _, err := d.request(ctx, c, "/share/url", requestOptions{method: http.MethodPost, body: map[string]any{
		"shareId": "", "fileIds": files, "folderIds": folders, "code": p.Password, "term": term, "amt": "",
		"showRecommend": 0, "showUpTime": 1, "showDownloads": 1, "showComments": 1, "showStars": 1, "showLikes": 1,
	}})
	if err != nil {
		return nil, fmt.Errorf("蓝奏优享分享提交未确认，请先核对官网记录：%w", err)
	}
	if nested := mapVal(data, "data"); data["shareUrl"] == nil && nested != nil {
		data = nested
	}
	link := strOf(data["shareUrl"])
	parsed, err := driveutil.ParseShareURL(link, "ilanzou.com")
	if err != nil || parsed.Scheme != "https" || !strings.HasPrefix(parsed.Path, "/s/") || len(parsed.Path) <= 3 {
		return nil, errors.New("未返回有效的蓝奏优享分享链接，请在官网核对")
	}
	record, err := d.findShare(ctx, c, link)
	if err != nil {
		return nil, fmt.Errorf("蓝奏优享分享已提交，无法核对分享记录：%w", err)
	}
	if record == nil || strOf(record["status"]) != "0" || (data["shareId"] != nil && strOf(record["shareId"]) != strOf(data["shareId"])) ||
		strOf(record["code"]) != p.Password || strOf(record["term"]) != strconv.Itoa(term) ||
		strOf(record["fileIds"]) != files || strOf(record["folderIds"]) != folders {
		return nil, errors.New("无法核实蓝奏优享分享对象、期限或提取码，请先在官网核对，避免重复创建")
	}
	return &model.ShareItem{AccountID: c.UserID, DriveID: c.DriveID, ShareID: strOf(record["shareId"]), ShareURL: link, SharePwd: p.Password, ShareName: p.ShareName, Expiration: p.Expiration, SharePolicy: "public", FileID: p.FileIDs[0], FileIDList: p.FileIDs, CreatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func (d *Driver) CancelShare(ctx context.Context, c drive.Context, entry model.ShareHistoryEntry) error {
	if entry.ShareID == "" || entry.ShareURL == "" || entry.AccountID != c.UserID || entry.DriveID != c.DriveID {
		return errors.New("蓝奏优享分享缺少匹配的账号、空间或分享标识")
	}
	record, err := d.findShare(ctx, c, entry.ShareURL)
	if err != nil {
		return err
	}
	if record == nil || strOf(record["shareId"]) != entry.ShareID {
		return errors.New("未找到与链接和分享 ID 匹配的记录，未执行取消")
	}
	_, _, err = d.request(ctx, c, "/share/cancel", requestOptions{method: http.MethodPost, body: map[string]string{"shareIds": entry.ShareID}})
	if err != nil {
		return err
	}
	record, err = d.findShare(ctx, c, entry.ShareURL)
	if err != nil {
		return fmt.Errorf("取消已提交，无法核对蓝奏优享分享列表：%w", err)
	}
	if record != nil {
		return errors.New("蓝奏优享仍返回此分享，请在官网核对取消结果")
	}
	return nil
}
