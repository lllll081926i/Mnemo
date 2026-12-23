package drive

import (
	"context"
	"errors"
	"strings"
)

// CopyReceipt 区分用于剪贴板去重的源 ID 与服务端分配的副本 ID。
type CopyReceipt struct {
	SourceID string `json:"sourceId"`
	TargetID string `json:"targetId,omitempty"`
	Name     string `json:"name,omitempty"`
}

type CopyReceiptDriver interface {
	CopyWithReceipt(ctx context.Context, c Context, sourceID, parent string) (*CopyReceipt, error)
}

func CopyFilesWithReceipt(ctx context.Context, userID, driveID string, ids []string, parent string) (receipts []CopyReceipt, err error) {
	d, c, err := driverAndCtx(userID, driveID)
	if err != nil {
		return nil, err
	}
	defer func() { err = withTokenPersist(err, c) }()
	if len(ids) == 0 {
		return nil, errors.New("请选择要复制的文件")
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, errors.New("缺少复制源文件 ID")
		}
	}
	if adapter, ok := d.(CopyReceiptDriver); ok {
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return receipts, err
			}
			receipt, err := adapter.CopyWithReceipt(ctx, c, id, parent)
			if err != nil {
				return receipts, err
			}
			if receipt == nil || receipt.SourceID != id || strings.TrimSpace(receipt.TargetID) == "" || receipt.TargetID == id {
				return receipts, errors.New("未能确认副本身份，请核对目标目录")
			}
			receipts = append(receipts, *receipt)
		}
		return receipts, nil
	}
	// 既有驱动只承诺操作结果，不能将其返回的源 ID 用作目标 ID。
	refs := make([]FileRef, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, FileRef{ID: id})
	}
	confirmed, err := d.Copy(ctx, c, refs, parent, "")
	if err != nil {
		return nil, err
	}
	if len(confirmed) != len(ids) {
		return nil, errors.New("网盘未确认全部复制结果，请核对目标目录")
	}
	for i, id := range ids {
		if strings.TrimSpace(confirmed[i]) == "" {
			return nil, errors.New("网盘未确认复制结果，请核对目标目录")
		}
		receipts = append(receipts, CopyReceipt{SourceID: id})
	}
	return receipts, nil
}
