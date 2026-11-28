package disks

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// BaseImage holds metadata about a resolved container image base disk.
type BaseImage struct {
	// ImageID is the local Podman image ID the disk was extracted from.
	ImageID string
	// Dir is the immutable cache directory containing the extracted disk.
	Dir string
	// DiskPath is the path to the disk file inside Dir.
	DiskPath string
}

// ResolveBaseImage resolves a container image reference to an immutable base
// disk in the cache, keyed by the local image ID. The image is pulled only if
// it is not already present in Podman's storage, so running `podman pull` on
// a moving tag is enough to pick up a newer base on the next create.
//
// The disk is extracted into a temporary directory inside the cache and then
// published with a single directory rename, so partial extractions are never
// mistaken for cache hits.
func ResolveBaseImage(image string) (*BaseImage, error) {
	if err := ensureImage(image); err != nil {
		return nil, err
	}

	imageID, err := resolveImageID(image)
	if err != nil {
		return nil, err
	}

	cacheDir, err := BaseContainerDiskDir(imageID)
	if err != nil {
		return nil, err
	}

	diskPath, err := FindExtractedDisk(cacheDir)
	if err != nil {
		return nil, fmt.Errorf("checking base cache %q: %w", cacheDir, err)
	}
	if diskPath != "" {
		fmt.Printf("Using cached containerdisk: %s\n", diskPath)
		return &BaseImage{ImageID: imageID, Dir: cacheDir, DiskPath: diskPath}, nil
	}

	root, err := ContainerDisksDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, fmt.Errorf("creating containerdisk cache dir %q: %w", root, err)
	}
	// Same filesystem as the final location so the publish rename is atomic.
	tmpDir, err := os.MkdirTemp(root, ".tmp-*")
	if err != nil {
		return nil, fmt.Errorf("creating temp dir for extraction: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	fmt.Printf("Extracting disk from %s...\n", image)
	if err := extractImageDisk(image, tmpDir); err != nil {
		return nil, err
	}

	diskPath, err = publishExtracted(tmpDir, cacheDir)
	if err != nil {
		return nil, fmt.Errorf("containerdisk %q: %w", image, err)
	}

	fmt.Printf("Base image cached at: %s\n", diskPath)
	return &BaseImage{ImageID: imageID, Dir: cacheDir, DiskPath: diskPath}, nil
}

// publishExtracted moves an extraction directory into its final cache
// location and returns the path of the published disk. If another process
// published the same image first, its copy is used instead.
func publishExtracted(tmpDir, finalDir string) (string, error) {
	diskPath, err := FindExtractedDisk(tmpDir)
	if err != nil {
		return "", fmt.Errorf("finding extracted disk: %w", err)
	}
	if diskPath == "" {
		return "", fmt.Errorf("no disk file found after extraction (expected disk.img or disk.qcow2 under /disk)")
	}

	// Base images are shared by every VM created from them; make them
	// read-only so nothing writes to them by accident.
	if err := os.Chmod(diskPath, 0444); err != nil {
		return "", fmt.Errorf("making base disk read-only: %w", err)
	}
	if err := os.Chmod(tmpDir, 0755); err != nil {
		return "", fmt.Errorf("setting base cache dir permissions: %w", err)
	}

	if err := os.Rename(tmpDir, finalDir); err != nil {
		if existing, findErr := FindExtractedDisk(finalDir); findErr == nil && existing != "" {
			return existing, nil
		}
		// A leftover directory without a usable disk; replace it.
		if !errors.Is(err, fs.ErrNotExist) {
			if rmErr := os.RemoveAll(finalDir); rmErr != nil {
				return "", fmt.Errorf("removing stale base cache dir %q: %w", finalDir, rmErr)
			}
			err = os.Rename(tmpDir, finalDir)
		}
		if err != nil {
			return "", fmt.Errorf("publishing extracted disk to %q: %w", finalDir, err)
		}
	}
	return filepath.Join(finalDir, filepath.Base(diskPath)), nil
}

// ensureImage pulls image unless it is already present in local storage.
func ensureImage(image string) error {
	if exec.Command("podman", "image", "exists", image).Run() == nil {
		return nil
	}
	fmt.Printf("Pulling containerdisk image %s...\n", image)
	cmd := exec.Command("podman", "pull", image)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pulling containerdisk %q: %w", image, err)
	}
	return nil
}

// resolveImageID returns the local image ID for an image reference.
func resolveImageID(image string) (string, error) {
	out, err := exec.Command("podman", "image", "inspect", "--format", "{{.Id}}", image).Output()
	if err != nil {
		return "", fmt.Errorf("inspecting image %q: %w", image, err)
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", fmt.Errorf("empty image ID for %q", image)
	}
	return id, nil
}

// extractImageDisk copies /disk/ out of image into destDir using a temporary
// container that is always removed afterwards.
func extractImageDisk(image, destDir string) error {
	out, err := exec.Command("podman", "create", image).Output()
	if err != nil {
		return fmt.Errorf("creating temp container from %q: %w", image, err)
	}
	cid := strings.TrimSpace(string(out))
	defer func() {
		if err := exec.Command("podman", "rm", cid).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: cleaning up temporary container %q failed: %v\n", cid, err)
		}
	}()

	cp := exec.Command("podman", "cp", cid+":/disk/.", destDir)
	cp.Stdout = os.Stdout
	cp.Stderr = os.Stderr
	if err := cp.Run(); err != nil {
		return fmt.Errorf("extracting disk from containerdisk %q: %w", image, err)
	}
	return nil
}

// CloneFile copies src to dst, using a reflink (CoW) clone where the
// filesystem supports it and a sparse copy otherwise. dst must not exist; it
// is created writable by the owner regardless of src's mode. On failure any
// partial dst is removed.
func CloneFile(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	out, err := exec.Command("cp", "--reflink=auto", "--sparse=always", src, dst).CombinedOutput()
	if err == nil {
		err = os.Chmod(dst, 0644)
	}
	if err != nil {
		os.Remove(dst)
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("copying %s to %s: %s: %w", src, dst, msg, err)
		}
		return fmt.Errorf("copying %s to %s: %w", src, dst, err)
	}
	return nil
}
