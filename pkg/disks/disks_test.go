package disks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolate(t *testing.T) (cache, data string) {
	t.Helper()
	cache, data = t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("XDG_DATA_HOME", data)
	return cache, data
}

func TestVMDiskPath_UsesXDGDataHome(t *testing.T) {
	_, data := isolate(t)
	got, err := VMDiskPath("myvm", "rootdisk")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(data, "podvirt", "vms", "myvm", "disks", "rootdisk.qcow2")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestVMDataDir_FallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	got, err := VMDataDir("myvm")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "share", "podvirt", "vms", "myvm")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestVMDataDir_RejectsRelativeXDGDataHome(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative/dir")
	if _, err := VMDataDir("myvm"); err == nil {
		t.Fatal("expected error for relative XDG_DATA_HOME")
	}
}

func TestPathHelpers_RejectUnsafeNames(t *testing.T) {
	isolate(t)
	for _, name := range []string{"", ".", "..", "../x", "a/b", `a\b`} {
		if _, err := VMDataDir(name); err == nil {
			t.Errorf("VMDataDir(%q): expected error", name)
		}
		if _, err := VMDiskPath("vm", name); err == nil {
			t.Errorf("VMDiskPath(vm, %q): expected error", name)
		}
		if _, err := BaseContainerDiskDir(name); err == nil {
			t.Errorf("BaseContainerDiskDir(%q): expected error", name)
		}
	}
}

func TestCleanTargets_ExcludeVMData(t *testing.T) {
	cache, data := isolate(t)
	targets, err := CleanTargets()
	if err != nil {
		t.Fatal(err)
	}
	var sawLegacy bool
	for _, target := range targets {
		if !strings.HasPrefix(target, filepath.Join(cache, "podvirt")+string(filepath.Separator)) {
			t.Errorf("target %q is outside the cache dir", target)
		}
		if strings.HasPrefix(target, data) {
			t.Errorf("target %q is inside the data dir", target)
		}
		if filepath.Base(target) == "resized-disks" {
			sawLegacy = true
		}
	}
	if !sawLegacy {
		t.Error("expected legacy resized-disks to be a clean target")
	}
}

func TestRemoveVMData(t *testing.T) {
	isolate(t)
	diskPath, err := VMDiskPath("myvm", "rootdisk")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(diskPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(diskPath, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveVMData("myvm"); err != nil {
		t.Fatal(err)
	}
	vmDir, _ := VMDataDir("myvm")
	if _, err := os.Stat(vmDir); !os.IsNotExist(err) {
		t.Errorf("expected %s removed, stat err = %v", vmDir, err)
	}
	// Removing again is not an error.
	if err := RemoveVMData("myvm"); err != nil {
		t.Errorf("second RemoveVMData: %v", err)
	}
}

func writeQcow2(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("QFI\xfbrest-of-image"), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestPublishExtracted_MovesDirAndRenamesQcow2(t *testing.T) {
	root := t.TempDir()
	tmp, err := os.MkdirTemp(root, ".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	writeQcow2(t, filepath.Join(tmp, "disk.img"))
	final := filepath.Join(root, "abc123")

	got, err := publishExtracted(tmp, final)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(final, "disk.qcow2"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("expected temp dir to be gone")
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0222 != 0 {
		t.Errorf("expected base disk to be read-only, mode %v", info.Mode())
	}
}

func TestPublishExtracted_NoDisk(t *testing.T) {
	root := t.TempDir()
	tmp := filepath.Join(root, ".tmp-x")
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := publishExtracted(tmp, filepath.Join(root, "abc")); err == nil {
		t.Fatal("expected error when no disk was extracted")
	}
	if _, err := os.Stat(filepath.Join(root, "abc")); !os.IsNotExist(err) {
		t.Error("expected nothing to be published")
	}
}

func TestPublishExtracted_UsesConcurrentlyPublishedCopy(t *testing.T) {
	root := t.TempDir()
	final := filepath.Join(root, "abc")
	if err := os.Mkdir(final, 0755); err != nil {
		t.Fatal(err)
	}
	writeQcow2(t, filepath.Join(final, "disk.qcow2"))

	tmp := filepath.Join(root, ".tmp-x")
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	writeQcow2(t, filepath.Join(tmp, "disk.qcow2"))

	got, err := publishExtracted(tmp, final)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(final, "disk.qcow2"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPublishExtracted_ReplacesStaleDir(t *testing.T) {
	root := t.TempDir()
	final := filepath.Join(root, "abc")
	if err := os.Mkdir(final, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(final, "junk"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	tmp := filepath.Join(root, ".tmp-x")
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	writeQcow2(t, filepath.Join(tmp, "disk.qcow2"))

	got, err := publishExtracted(tmp, final)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Errorf("expected published disk at %s: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(final, "junk")); !os.IsNotExist(err) {
		t.Error("expected stale contents to be replaced")
	}
}

func TestCloneFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "base.qcow2")
	writeQcow2(t, src)
	if err := os.Chmod(src, 0444); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "copy.qcow2")

	if err := CloneFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "QFI\xfbrest-of-image" {
		t.Errorf("unexpected contents %q", got)
	}
	info, _ := os.Stat(dst)
	if info.Mode().Perm()&0200 == 0 {
		t.Errorf("expected clone to be writable, mode %v", info.Mode())
	}

	if err := CloneFile(src, dst); err == nil {
		t.Error("expected error when destination exists")
	}
}

func TestCloneFile_FailureLeavesNoPartialFile(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "copy.qcow2")
	if err := CloneFile(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("expected error for missing source")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Error("expected no destination file after failure")
	}
}
