package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"mnemo-go/internal/model"
)

// ManagedTrashDriver 使用普通文件夹和不可变的文件 ID，和服务商的原生回收站分开。
type ManagedTrashDriver interface {
	ManagedTrashRoot(context.Context, Context, string) (string, error)
	ManagedTrashMkdir(context.Context, Context, string, string) (string, error)
	ManagedTrashItem(context.Context, Context, string) (*model.File, error)
	ManagedTrashMove(context.Context, Context, string, string) error
}

type managedBin struct {
	Driver
	ManagedTrashDriver
	account Context
	journal DeletionJournal
}

func openManagedBin(user, space string) (*managedBin, error) {
	d, c, err := driverAndCtx(user, space)
	if err != nil {
		return nil, err
	}
	adapter, ok := d.(ManagedTrashDriver)
	if !ok || !d.Capabilities().ManagedTrash {
		return nil, NotSupported("Mnemo 回收站")
	}
	if c.Token == nil || user == "" || space == "" {
		return nil, ErrUnauthorized
	}
	journal := deletionJournal()
	if journal == nil {
		return nil, errors.New("回收站记录存储未就绪")
	}
	return &managedBin{d, adapter, c, journal}, nil
}

func protectManagedTrash(d Driver, c Context, ids []string) error {
	if !d.Capabilities().ManagedTrash {
		return nil
	}
	journal := deletionJournal()
	if journal == nil {
		return errors.New("回收站记录存储未就绪")
	}
	records, err := journal.ListDeletionRecords(c.UserID, c.DriveID)
	if err != nil {
		return err
	}
	targets := map[string]bool{}
	for _, id := range ids {
		targets[id] = true
	}
	for _, r := range records {
		if activeBinRecord(r) && (targets[r.FileID] || targets[r.BinID]) {
			return errors.New("选中项含有待还原的文件，请从 Mnemo 回收站处理")
		}
	}
	return nil
}

func activeBinRecord(r model.DeletionRecord) bool {
	return r.IDKind == "mnemo" && r.Status != "restored" && r.Status != "discarded"
}

// 同步只排除已登记的实际目录 ID，普通同名文件夹仍参与同步。
func ManagedTrashFolders(user, space string) (map[string]bool, error) {
	ids := map[string]bool{}
	journal := deletionJournal()
	if journal == nil || !RegistryCaps(ProviderOf(user, space, "")).ManagedTrash {
		return ids, nil
	}
	records, err := journal.ListDeletionRecords(user, space)
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		if r.IDKind == "mnemo" {
			ids[r.BinID] = true
		}
	}
	return ids, nil
}

func (b *managedBin) verifyBin(ctx context.Context, r model.DeletionRecord) error {
	folder, err := b.ManagedTrashItem(ctx, b.account, r.BinID)
	if err != nil {
		return err
	}
	if folder == nil || !folder.IsDir || folder.FileID != r.BinID || folder.Name != r.BinName || folder.ParentFileID != r.BinRoot {
		return errors.New("回收站目录已改名、移动或身份不符")
	}
	return nil
}

func ListManagedTrash(ctx context.Context, user, space string) (rows []model.DeletionRecord, err error) {
	b, err := openManagedBin(user, space)
	if err != nil {
		return nil, err
	}
	defer func() { err = withTokenPersist(err, b.account) }()
	return b.list(ctx)
}

func (b *managedBin) list(ctx context.Context) ([]model.DeletionRecord, error) {
	records, err := b.journal.ListDeletionRecords(b.account.UserID, b.account.DriveID)
	if err != nil {
		return nil, err
	}
	contents := map[string]map[string]model.File{}
	rows := []model.DeletionRecord{}
	for _, r := range records {
		if !activeBinRecord(r) {
			continue
		}
		if _, ok := contents[r.BinID]; !ok {
			items := map[string]model.File{}
			if err := b.verifyBin(ctx, r); err == nil {
				files, e := b.List(ctx, b.account, r.BinID, nil)
				if e == nil {
					for _, f := range files {
						items[f.FileID] = f
					}
				}
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			contents[r.BinID] = items
		}
		file, ok := contents[r.BinID][r.FileID]
		if ok && r.Status != "discard_pending" && file.ParentFileID == r.BinID && file.Name == r.Name && file.IsDir == r.IsDir {
			r.Status = "stored"
			r.Size = file.Size
		} else {
			r.Status = "unverified"
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].DeletedAt > rows[j].DeletedAt })
	return rows, nil
}

func ChangeManagedTrash(ctx context.Context, user, space, action string, ids []string) (err error) {
	b, err := openManagedBin(user, space)
	if err != nil {
		return err
	}
	defer func() { err = withTokenPersist(err, b.account) }()
	return b.change(ctx, action, ids)
}

func (b *managedBin) change(ctx context.Context, action string, ids []string) error {
	if len(ids) == 0 || action != "put" && action != "restore" && action != "native" {
		return errors.New("回收站操作或目标无效")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || seen[id] {
			return errors.New("文件 ID 缺失或重复")
		}
		seen[id] = true
	}
	unlock, err := LockTarget(ctx, b.account.UserID, b.account.DriveID, "mnemo-bin", "change")
	if err != nil {
		return err
	}
	defer unlock()
	release, err := lockDeletionItems(ctx, b.account, ids)
	if err != nil {
		return err
	}
	defer release()
	for i, id := range ids {
		if err := b.changeOne(ctx, action, id); err != nil {
			return fmt.Errorf("已确认 %d/%d 项，操作停止，请刷新核对。%w", i, len(ids), err)
		}
	}
	return nil
}

func (b *managedBin) changeOne(ctx context.Context, action, id string) error {
	c := b.account
	records, err := b.journal.ListDeletionRecords(c.UserID, c.DriveID)
	if err != nil {
		return err
	}
	var r model.DeletionRecord
	bins := map[string]bool{}
	for _, entry := range records {
		if entry.IDKind != "mnemo" {
			continue
		}
		bins[entry.BinID] = true
		if entry.FileID == id && activeBinRecord(entry) {
			r = entry
		}
	}
	if bins[id] {
		return errors.New("不能将回收站目录移入自身")
	}
	if action != "put" && r.FileID == "" {
		return errors.New("当前账号和空间没有该回收记录")
	}
	root, err := b.ManagedTrashRoot(ctx, c, id)
	if err != nil {
		return err
	}
	file, err := b.ManagedTrashItem(ctx, c, id)
	if err != nil {
		return err
	}
	if file == nil || file.FileID != id || file.ParentFileID == "" || root == "" || id == root {
		return errors.New("文件身份或原位置无法确认")
	}
	if action == "put" {
		if bins[file.ParentFileID] {
			return errors.New("文件已在 Mnemo 回收站内")
		}
		if r.FileID != "" && (r.BinRoot != root || file.ParentFileID != r.ParentID) {
			return errors.New("上次回收位置已变化，请先核对")
		}
		parentName := "根目录"
		if file.ParentFileID != root {
			parent, err := b.ManagedTrashItem(ctx, c, file.ParentFileID)
			if err != nil {
				return err
			}
			if parent == nil || !parent.IsDir || parent.FileID != file.ParentFileID {
				return errors.New("原目录身份无效")
			}
			parentName = parent.Name
		}
		r = model.DeletionRecord{UserID: c.UserID, DriveID: c.DriveID, IDKind: "mnemo", FileID: id, Name: file.Name, IsDir: file.IsDir, Size: file.Size, ParentID: file.ParentFileID, ParentName: parentName, BinRoot: root, DeletedAt: time.Now().Unix()}
		if err := b.chooseBin(ctx, &r, records); err != nil {
			return err
		}
		return b.move(ctx, r, false)
	}
	if root != r.BinRoot || file.Name != r.Name || file.IsDir != r.IsDir {
		return errors.New("项目已改名或空间已变化，请在网盘核对")
	}
	if file.ParentFileID == r.ParentID && action == "restore" {
		r.Status = "restored"
		return b.journal.SaveDeletionRecords([]model.DeletionRecord{r})
	}
	if file.ParentFileID != r.BinID {
		return errors.New("项目已离开原回收站目录，请在网盘核对")
	}
	if err := b.verifyBin(ctx, r); err != nil {
		return err
	}
	if action == "native" {
		if r.Status == "discard_pending" {
			return errors.New("上次移入网盘回收站的结果待核对，未重复删除")
		}
		r.Status = "discard_pending"
		if err := b.journal.SaveDeletionRecords([]model.DeletionRecord{r}); err != nil {
			return err
		}
		completed, err := trashWithCheckpoint(ctx, b.Driver, c, []string{id}, b.journal, &r)
		if err != nil {
			return err
		}
		if len(completed) != 1 || completed[0] != id {
			return errors.New("网盘回收结果未确认")
		}
		r.Status = "discarded"
		return b.journal.SaveDeletionRecords([]model.DeletionRecord{r})
	}
	if r.ParentID != root {
		parent, err := b.ManagedTrashItem(ctx, c, r.ParentID)
		if err != nil {
			return fmt.Errorf("原目录不可用，请先恢复原目录。%w", err)
		}
		if parent == nil || !parent.IsDir || parent.FileID != r.ParentID || bins[parent.ParentFileID] {
			return errors.New("请先恢复原目录")
		}
	}
	conflicts, err := b.conflicts(ctx, r.ParentID, r.Name)
	if err != nil {
		return err
	}
	if conflicts {
		return errors.New("原目录已有同名项目，请先处理重名，未覆盖原文件")
	}
	return b.move(ctx, r, true)
}

func (b *managedBin) conflicts(ctx context.Context, parent, name string) (bool, error) {
	files, err := b.List(ctx, b.account, parent, nil)
	if err != nil {
		return false, err
	}
	for _, file := range files {
		if strings.EqualFold(file.Name, name) {
			return true, nil
		}
	}
	return false, nil
}

func (b *managedBin) chooseBin(ctx context.Context, r *model.DeletionRecord, records []model.DeletionRecord) error {
	seen := map[string]bool{}
	for _, old := range records {
		if old.IDKind != "mnemo" || old.BinRoot != r.BinRoot || seen[old.BinID] {
			continue
		}
		seen[old.BinID] = true
		if err := b.verifyBin(ctx, old); err != nil {
			continue
		}
		conflict, err := b.conflicts(ctx, old.BinID, r.Name)
		if err != nil {
			return err
		}
		if conflict {
			continue
		}
		r.BinID, r.BinName = old.BinID, old.BinName
		return nil
	}
	var nonce [6]byte
	rand.Read(nonce[:])
	r.BinName = fmt.Sprintf("Mnemo 回收站-%x", nonce)
	id, err := b.ManagedTrashMkdir(ctx, b.account, r.BinRoot, r.BinName)
	if err != nil {
		return err
	}
	if id == "" || id == r.FileID || id == r.BinRoot || id == r.ParentID {
		return errors.New("回收站目录 ID 无效")
	}
	r.BinID = id
	return b.verifyBin(ctx, *r)
}

func (b *managedBin) move(ctx context.Context, r model.DeletionRecord, restore bool) error {
	source, target, status := r.ParentID, r.BinID, "stored"
	r.Status = "put_pending"
	if restore {
		source, target, status = r.BinID, r.ParentID, "restored"
		r.Status = "restore_pending"
	}
	current, err := b.ManagedTrashItem(ctx, b.account, r.FileID)
	if err != nil {
		return err
	}
	if current == nil || current.FileID != r.FileID || current.ParentFileID != source || current.Name != r.Name || current.IsDir != r.IsDir {
		return errors.New("项目已变化，未移动")
	}
	if err := b.journal.SaveDeletionRecords([]model.DeletionRecord{r}); err != nil {
		return fmt.Errorf("保存原位置失败，未移动文件。%w", err)
	}
	moveErr := b.ManagedTrashMove(ctx, b.account, r.FileID, target)
	saved, err := b.ManagedTrashItem(ctx, b.account, r.FileID)
	if err != nil || saved == nil || saved.FileID != r.FileID || saved.ParentFileID != target || saved.Name != r.Name || saved.IsDir != r.IsDir {
		return errors.Join(errors.New("移动结果待核对，请刷新回收站"), moveErr, err)
	}
	r.Status = status
	if err := b.journal.SaveDeletionRecords([]model.DeletionRecord{r}); err != nil {
		return fmt.Errorf("文件已移动，本地记录待核对。%w", err)
	}
	return nil
}
