package disks

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/brianmcarey/podvirt/pkg/util"
)

// FindExtractedDisk searches for a disk file in dir, returning its path or
// an empty string if none is found. If disk.img has qcow2 magic bytes it is
// renamed to disk.qcow2 first.
func FindExtractedDisk(dir string) (string, error) {
	imgPath := filepath.Join(dir, "disk.img")
	qcow2Path := filepath.Join(dir, "disk.qcow2")

	if _, err := os.Stat(qcow2Path); err == nil {
		return qcow2Path, nil
	}
	if _, err := os.Stat(imgPath); err == nil {
		if util.IsQcow2Image(imgPath) {
			if err := os.Rename(imgPath, qcow2Path); err != nil {
				return "", fmt.Errorf("renaming extracted qcow2 image %q to %q: %w", imgPath, qcow2Path, err)
			}
			return qcow2Path, nil
		}
		return imgPath, nil
	}
	return "", nil
}
