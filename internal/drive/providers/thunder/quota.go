package thunder

import (
	"bytes"
	"context"
	"errors"
	"net/http"
)

type quotaBytes integer

func (value *quotaBytes) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == `""` || string(data) == "null" {
		return errors.New("迅雷容量字段不能为空")
	}
	var parsed integer
	if err := parsed.UnmarshalJSON(data); err != nil {
		return err
	}
	*value = quotaBytes(parsed)
	return nil
}

func (cl *client) refreshQuota(ctx context.Context) error {
	var result struct {
		Quota *struct {
			Limit *quotaBytes `json:"limit"`
			Usage *quotaBytes `json:"usage"`
			Used  *quotaBytes `json:"used"`
		} `json:"quota"`
	}
	if err := cl.request(ctx, http.MethodGet, "/about", nil, &result); err != nil {
		return err
	}
	if result.Quota == nil || result.Quota.Limit == nil || *result.Quota.Limit <= 0 {
		return errors.New("迅雷容量响应缺少有效的总容量")
	}
	usedVal := result.Quota.Usage
	if usedVal == nil {
		usedVal = result.Quota.Used
	}
	if usedVal == nil {
		return errors.New("迅雷容量响应缺少有效的已用容量")
	}
	used := max(int64(0), int64(*usedVal))
	cl.token.TotalSize = int64(*result.Quota.Limit)
	cl.token.UsedSize = min(used, cl.token.TotalSize)
	cl.token.FreeSize = max(0, cl.token.TotalSize-cl.token.UsedSize)
	cl.changed = true
	return nil
}
