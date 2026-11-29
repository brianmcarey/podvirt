package disks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	baseDirName             = "podvirt"
	vmsDataSubdir           = "vms"
	disksSubdir             = "disks"
	containerdiskBaseSubdir = "containerdisks"
	qemuSupportSubdir       = "qemu-support"
	qemuCapsSubdir          = "qemu-caps"
	libvirtLogsSubdir       = "libvirt-logs"

	// legacyResizedDisksSubdir held per-VM resized disks before they moved to
	// the per-VM data directory. It is still cleaned so old copies don't leak.
	legacyResizedDisksSubdir = "resized-disks"
)

// BaseCacheDir returns the root directory for immutable base images and
// QEMU support assets under $XDG_CACHE_HOME/podvirt (or ~/.cache/podvirt).
func BaseCacheDir() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("finding user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, baseDirName), nil
}

// userDataDir mirrors os.UserCacheDir for $XDG_DATA_HOME, falling back to
// ~/.local/share.
func userDataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("path in $XDG_DATA_HOME is relative")
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home dir: %w", err)
	}
	return filepath.Join(home, ".local", "share"), nil
}

// ValidatePathComponent rejects values that are unsafe to use as a single
// path element (empty, ".", "..", or containing a path separator).
func ValidatePathComponent(kind, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("invalid %s %q: must be a single path component", kind, name)
	}
	return nil
}

// VMDataDir returns the root directory for per-VM writable data under
// $XDG_DATA_HOME/podvirt/vms/<vm-id> (or ~/.local/share/podvirt/vms/<vm-id>).
// The vmID is a stable identifier; callers should use vm.Metadata.Name.
func VMDataDir(vmID string) (string, error) {
	if err := ValidatePathComponent("VM name", vmID); err != nil {
		return "", err
	}
	dataDir, err := userDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, baseDirName, vmsDataSubdir, vmID), nil
}

// VMDisksDir returns the disks subdirectory for a VM.
func VMDisksDir(vmID string) (string, error) {
	base, err := VMDataDir(vmID)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, disksSubdir), nil
}

// VMDiskPath returns the path of a VM's private writable copy of a disk.
func VMDiskPath(vmID, diskName string) (string, error) {
	if err := ValidatePathComponent("disk name", diskName); err != nil {
		return "", err
	}
	dir, err := VMDisksDir(vmID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, diskName+".qcow2"), nil
}

// RemoveVMData deletes all per-VM writable data (including disks) for vmID.
// It is not an error if the directory does not exist.
func RemoveVMData(vmID string) error {
	dir, err := VMDataDir(vmID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing VM data dir %q: %w", dir, err)
	}
	return nil
}

// ContainerDisksDir returns the root of the extracted containerdisk cache.
func ContainerDisksDir() (string, error) {
	cacheRoot, err := BaseCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheRoot, containerdiskBaseSubdir), nil
}

// BaseContainerDiskDir returns the directory for a specific container image's
// extracted base disk under $XDG_CACHE_HOME/podvirt/containerdisks/<image-id>.
func BaseContainerDiskDir(imageID string) (string, error) {
	if err := ValidatePathComponent("image ID", imageID); err != nil {
		return "", err
	}
	root, err := ContainerDisksDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, imageID), nil
}

// QemuSupportDir returns the directory for QEMU wrapper assets.
func QemuSupportDir() (string, error) {
	cacheRoot, err := BaseCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheRoot, qemuSupportSubdir), nil
}

// QemuCapsDir returns the directory for QEMU capability cache.
func QemuCapsDir() (string, error) {
	cacheRoot, err := BaseCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheRoot, qemuCapsSubdir), nil
}

// LibvirtLogsDir returns the directory for libvirt/QEMU logs.
func LibvirtLogsDir() (string, error) {
	cacheRoot, err := BaseCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheRoot, libvirtLogsSubdir), nil
}

// CleanTargets returns all cache subdirectories that are safe to remove
// without affecting per-VM writable data. This is used by the clean-cache
// command.
func CleanTargets() ([]string, error) {
	cacheRoot, err := BaseCacheDir()
	if err != nil {
		return nil, err
	}
	return []string{
		filepath.Join(cacheRoot, qemuCapsSubdir),
		filepath.Join(cacheRoot, qemuSupportSubdir),
		filepath.Join(cacheRoot, libvirtLogsSubdir),
		filepath.Join(cacheRoot, containerdiskBaseSubdir),
		filepath.Join(cacheRoot, legacyResizedDisksSubdir),
	}, nil
}
