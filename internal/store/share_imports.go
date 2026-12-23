package store

import (
	"os"
	"strings"

	"mnemo-go/internal/model"
)

const shareImportsFile = "share_imports.json"

func (s *Store) ListShareImports(accountID, driveID string) ([]model.ShareImportReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var receipts []model.ShareImportReceipt
	if err := s.readJSON(shareImportsFile, &receipts); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	result := []model.ShareImportReceipt{}
	for _, receipt := range receipts {
		if receipt.AccountID == accountID && receipt.DriveID == driveID {
			result = append(result, receipt)
		}
	}
	return result, nil
}

func (s *Store) SaveShareImport(receipt model.ShareImportReceipt) error {
	if strings.TrimSpace(receipt.ID) == "" || strings.TrimSpace(receipt.AccountID) == "" || len(receipt.Items) == 0 {
		return errInvalid("转存回执身份无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var receipts []model.ShareImportReceipt
	if err := s.readJSON(shareImportsFile, &receipts); err != nil && !os.IsNotExist(err) {
		return err
	}
	receipt.HistorySaved = true
	for index, existing := range receipts {
		if existing.ID == receipt.ID && existing.AccountID == receipt.AccountID && existing.DriveID == receipt.DriveID {
			receipts[index] = receipt
			return s.writeJSONUnlocked(shareImportsFile, receipts)
		}
	}
	return s.writeJSONUnlocked(shareImportsFile, append(receipts, receipt))
}

func (s *Store) ClearShareImportsForAccount(accountID string) error {
	return s.clearImports(accountID, false)
}
func (s *Store) ClearFinishedShareImportsForAccount(accountID string) error {
	return s.clearImports(accountID, true)
}
func (s *Store) clearImports(accountID string, keepPending bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var receipts []model.ShareImportReceipt
	if err := s.readJSON(shareImportsFile, &receipts); err != nil && !os.IsNotExist(err) {
		return err
	}
	kept := receipts[:0]
	for _, receipt := range receipts {
		if receipt.AccountID != accountID || keepPending && pendingImport(receipt) {
			kept = append(kept, receipt)
		}
	}
	return s.writeJSONUnlocked(shareImportsFile, kept)
}

func pendingImport(receipt model.ShareImportReceipt) bool {
	for _, item := range receipt.Items {
		if item.Status != "completed" && item.Status != "failed" {
			return true
		}
	}
	return false
}

type AccountRecordCounts struct {
	Managed   int `json:"managed"`
	Deletions int `json:"deletions"`
	Finished  int `json:"finished"`
	Pending   int `json:"pending"`
}

func (s *Store) AccountRecordCounts(userID string) (counts AccountRecordCounts, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var receipts []model.ShareImportReceipt
	if err := s.readJSON(shareImportsFile, &receipts); err != nil && !os.IsNotExist(err) {
		return counts, err
	}
	var records []model.DeletionRecord
	if err := s.readJSON(deletionsFile, &records); err != nil && !os.IsNotExist(err) {
		return counts, err
	}
	for _, r := range records {
		if r.UserID == userID {
			counts.Deletions++
			if r.IDKind == "mnemo" && r.Status != "restored" && r.Status != "discarded" {
				counts.Managed++
			}
		}
	}
	for _, r := range receipts {
		if r.AccountID != userID {
			continue
		}
		if pendingImport(r) {
			counts.Pending++
		} else {
			counts.Finished++
		}
	}
	return counts, nil
}
