//go:build !windows && !linux && !darwin

package dlengine

import "os"

func renameExclusive(source, target string) error {
	if err := os.Link(source, target); err != nil {
		return err
	}
	_ = os.Remove(source)
	return nil
}
