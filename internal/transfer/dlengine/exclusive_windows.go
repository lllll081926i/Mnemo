package dlengine

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func renameExclusive(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func replaceDownloadFile(source, target string) error {
	// Windows 文件读取句柄可能暂时不允许重命名。
	for attempt := 0; ; attempt++ {
		err := os.Rename(source, target)
		if err == nil || attempt >= 5 || !(errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
}
