//go:build !windows

package dlengine

import "os"

func replaceDownloadFile(source, target string) error {
	return os.Rename(source, target)
}
