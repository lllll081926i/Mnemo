package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteExportFilePreservesExistingDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "文档.pdf")
	if err := writeExportFile(path, nil); err == nil {
		t.Fatal("不应写入空结果")
	}
	if err := writeExportFile(path, []byte("原文")); err != nil {
		t.Fatal(err)
	}
	if err := writeExportFile(path, []byte("替换")); err == nil {
		t.Fatal("不应覆盖文件")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "原文" {
		t.Fatal("原文件已改变")
	}
}
