package drive

import "context"

// ExportDriver 将网盘原生文档转换成用户指定的文件格式。
type ExportDriver interface {
	ExportFile(context.Context, Context, string, string) ([]byte, error)
}

func ExportFile(ctx context.Context, userID, driveID, fileID, format string) (data []byte, err error) {
	d, c, err := driverAndCtx(userID, driveID)
	if err != nil {
		return nil, err
	}
	exporter, ok := d.(ExportDriver)
	if !ok || !d.Capabilities().Export {
		return nil, NotSupported("文档导出")
	}
	defer func() { err = withTokenPersist(err, c) }()
	return exporter.ExportFile(ctx, c, fileID, format)
}
