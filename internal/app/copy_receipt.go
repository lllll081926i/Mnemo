package app

import "mnemo-go/internal/drive"

// CopyFilesWithReceipt 保留原 CopyFiles 契约，向新界面提供副本身份。
func (a *App) CopyFilesWithReceipt(userID, driveID string, ids []string, parent string) ([]drive.CopyReceipt, error) {
	return drive.CopyFilesWithReceipt(a.appContext(), userID, driveID, ids, parent)
}
