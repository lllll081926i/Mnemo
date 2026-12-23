package ilanzou

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"mnemo-go/internal/drive"
	"mnemo-go/internal/model"
)

func (d *Driver) Search(ctx context.Context, c drive.Context, keyword string) ([]model.File, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, errors.New("请输入文件名")
	}
	var result []model.File
	ids := map[string]bool{}
	for page := 1; page <= 100; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, _, err := d.request(ctx, c, "/record/search/list", requestOptions{query: map[string]string{
			"search": keyword, "offset": strconv.Itoa(page), "folderId": "0", "type": "0", "limit": "60",
		}})
		if err != nil {
			return nil, err
		}
		if nested := mapVal(data, "data"); data["list"] == nil && nested != nil {
			data = nested
		}
		rows, ok := data["list"].([]any)
		items := rawItems(rows)
		if !ok || len(items) != len(rows) {
			return nil, errors.New("蓝奏优享搜索列表格式无效")
		}
		for _, item := range items {
			parent := item.ParentID
			if item.FileType != 2 && parent == 0 {
				parent = item.FolderID
			}
			file := mapILanzouItem(item, c.DriveID, strconv.FormatInt(parent, 10))
			if isRootSentinel(file.FileID) || file.Name == "" || ids[file.FileID] {
				return nil, errors.New("蓝奏优享搜索返回无效或重复的文件标识")
			}
			ids[file.FileID] = true
			result = append(result, file)
		}
		pages := numOf(data["totalPage"])
		if pages > 0 && int64(page) >= pages || pages == 0 && len(items) < 60 {
			return result, nil
		}
		if len(items) == 0 {
			return nil, errors.New("蓝奏优享搜索提前返回空页")
		}
	}
	return nil, errors.New("蓝奏优享搜索结果超过 100 页，请缩小搜索范围")
}
