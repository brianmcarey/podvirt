# Storage and Cache Behavior

This document explains how `podvirt` handles local disk images, container disks, the shared cache under `~/.cache/podvirt/`, and per-VM disks under `~/.local/share/podvirt/vms/`.

## Local disk images

A local disk is referenced with:

```yaml
disks:
  - name: rootdisk
    source:
      image: /path/to/disk.qcow2
```

At `podvirt create` time, the path must already exist on the host.

`podvirt` mounts the disk into the `virt-launcher` container at the path expected by KubeVirt's standalone disk layout.

Without a size, the disk is used in place, so the VM writes directly to that file.

If `disk.size` / `--disk-size` is set, `podvirt` first creates a self-contained qcow2 copy in the VM's data directory (`~/.local/share/podvirt/vms/<vm-name>/disks/`), resizes that copy, and then mounts the copy instead of the original file. The source image is never modified in place.

## Container disks

A container disk is referenced with:

```yaml
disks:
  - name: rootdisk
    source:
      containerImage: quay.io/containerdisks/fedora:43
```

During `podvirt create`:

1. the OCI image is pulled with Podman, unless it is already in Podman's local storage
2. if no base disk exists in the cache for that image ID, `/disk/` is copied out of a temporary container into `~/.cache/podvirt/containerdisks/<image-id>/` and marked read-only
3. the VM gets its own writable qcow2 copy at `~/.local/share/podvirt/vms/<vm-name>/disks/<disk-name>.qcow2` (a reflink clone on filesystems that support it, such as btrfs and XFS)
4. if `size` is set, that private copy is grown

The base image is shared and never written to, so VMs created from the same container image do not affect each other.

## Cache layout

`~/.cache/podvirt/` (or `$XDG_CACHE_HOME/podvirt/`) holds data that can be recreated:

- `containerdisks/` — immutable base disks extracted from container images, keyed by image ID
- `qemu-caps/` — cached QEMU capability probes
- `qemu-support/` — generated helper/wrapper assets
- `libvirt-logs/` — extra logs preserved when `PODVIRT_DEBUG=1`
- `resized-disks/` — legacy per-VM copies from older podvirt versions; no longer created

These paths are safe to delete; they will be recreated as needed.

`~/.local/share/podvirt/vms/<vm-name>/` (or `$XDG_DATA_HOME/podvirt/vms/<vm-name>/`) holds each VM's private writable disks. This is VM state, not cache: it is only removed by `podvirt delete <vm-name>`.

## Cache reuse

Base disks are cached by local image ID. Re-running `podvirt create` with the same container image reuses the extracted base disk instead of pulling and extracting it again; only the per-VM copy is made.

`podvirt` does not re-pull an image that is already present locally, so a moving tag such as `fedora:43` stays at the version you first pulled. To pick up a newer image, run `podman pull <image>`; the next `podvirt create` sees the new image ID and extracts a fresh base disk.

## Cleaning cache

Use:

```bash
podvirt clean-cache
```

or:

```bash
podvirt clean-cache --force
```

This only removes cached `podvirt` artifacts. It does **not** remove:

- user-supplied local disk files
- per-VM disks under `~/.local/share/podvirt/vms/`
- existing VM containers
- images in Podman's own storage

It removes extracted base disks, so the next `podvirt create` from a container image has to extract it again. Existing VMs keep working because they use their own copies.

> VMs created by podvirt versions before per-VM disks still reference `containerdisks/` or `resized-disks/` directly. Recreate those VMs before running `clean-cache`.

## Format handling

`podvirt` supports both raw and qcow2 local disk usage. For extracted container disks, it detects qcow2 content and preserves that information so the QEMU wrapper can configure the guest launch correctly.

If extracted-disk format handling fails, `podvirt create` now returns an explicit error instead of silently continuing with a potentially incorrect path.

## Recommendations

- Use qcow2 cloud images for convenience and smaller download size.
- Keep large custom VM images outside the cache tree and reference them with `source.image`.
- Use `clean-cache` to reclaim space used by extracted base disks or to refresh cached helper state.
- Use `podvirt delete` to reclaim a VM's private disk space.
