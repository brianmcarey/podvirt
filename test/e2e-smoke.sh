#!/usr/bin/env bash
# e2e smoke test for podvirt
# Uses a container disk (no local image needed) so it's self-contained.
# Boots a real VM and verifies the guest over SSH, so it needs /dev/kvm and
# a running rootless Podman socket.
# Run from the repo root: bash test/e2e-smoke.sh
#
# Environment:
#   BINARY          podvirt binary to test            (default ./bin/podvirt)
#   LAUNCHER_IMAGE  virt-launcher image override      (default: podvirt's default)
#   SSH_PORT        host port forwarded to guest :22  (default 2222)
#   BOOT_TIMEOUT    seconds to wait for domain running (default 300)
#   SSH_TIMEOUT     seconds to wait for guest SSH      (default 300)

set -uo pipefail

BINARY="${BINARY:-./bin/podvirt}"
LAUNCHER_IMAGE="${LAUNCHER_IMAGE:-}"
SSH_PORT="${SSH_PORT:-2222}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-300}"
SSH_TIMEOUT="${SSH_TIMEOUT:-300}"
VM_NAME="e2e-smoke-$$"
CONTAINER="podvirt-${VM_NAME}"
VM_DATA_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/podvirt/vms/${VM_NAME}"
IMAGE="quay.io/containerdisks/fedora:43"
GUEST_USER="fedora"
DISK_SIZE_GIB=12
PASS=0
FAIL=0

WORKDIR="$(mktemp -d)"
SSH_KEY="${WORKDIR}/id_ed25519"
ssh-keygen -q -t ed25519 -N '' -C "podvirt-e2e" -f "$SSH_KEY"

green() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
red()   { printf '\033[31m✗ %s\033[0m\n' "$*"; }

pass() { green "$1"; (( PASS++ )) || true; }
fail() { red "$1"; (( FAIL++ )) || true; }

assert_contains() {
    local label="$1" needle="$2" haystack="$3"
    if echo "$haystack" | grep -q -- "$needle"; then
        pass "$label"
    else
        fail "$label (expected to find: '$needle')"
        echo "  output was: $haystack"
    fi
}

assert_not_contains() {
    local label="$1" needle="$2" haystack="$3"
    if echo "$haystack" | grep -q -- "$needle"; then
        fail "$label (expected NOT to find: '$needle')"
        echo "  output was: $haystack"
    else
        pass "$label"
    fi
}

container_state() {
    podman inspect "$CONTAINER" --format '{{.State.Status}}' 2>/dev/null || echo "missing"
}

guest_ssh() {
    timeout 30 ssh -4 -i "$SSH_KEY" -p "$SSH_PORT" \
        -o BatchMode=yes -o ConnectTimeout=10 \
        -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
        "${GUEST_USER}@127.0.0.1" "$@" </dev/null
}

dump_diagnostics() {
    echo ""
    echo "--- Diagnostics ---"
    "$BINARY" status "$VM_NAME" 2>&1 || true
    echo ""
    echo "### container logs (errors/panics, last 40):"
    podman logs "$CONTAINER" 2>&1 \
        | grep -E '"level":"(error|warning)"|panic|^\s+[a-z].*\.go:[0-9]+' \
        | grep -v dmidecode | tail -40 || true
    echo ""
    echo "### guest serial console (last 40 lines):"
    podman exec "$CONTAINER" sh -c 'cat /var/run/kubevirt-private/*/virt-serial0-log' 2>/dev/null \
        | tr -d '\r' | grep -v '^\s*$' | tail -40 || echo "(unavailable)"
}

DIAGNOSED=false
cleanup() {
    if [[ $FAIL -gt 0 ]] && ! $DIAGNOSED && [[ "$(container_state)" != "missing" ]]; then
        dump_diagnostics
    fi
    echo ""
    echo "--- Cleanup ---"
    "$BINARY" delete "$VM_NAME" --force >/dev/null 2>&1 && echo "Deleted $VM_NAME" || echo "Nothing to clean up"
    rm -rf "$WORKDIR"
}
trap cleanup EXIT

launcher_args=()
if [[ -n "$LAUNCHER_IMAGE" ]]; then
    launcher_args=(--launcher-image "$LAUNCHER_IMAGE")
fi

echo "================================================"
echo " podvirt e2e smoke test"
echo " VM name  : $VM_NAME"
echo " Binary   : $BINARY"
echo " Launcher : ${LAUNCHER_IMAGE:-(default)}"
echo "================================================"
echo ""

# ── 1. Create ─────────────────────────────────────────────────────────────────
echo "--- Create ---"
out=$("$BINARY" create \
    --name "$VM_NAME" \
    --cpus 1 \
    --memory 1Gi \
    --image "$IMAGE" \
    --disk-size "${DISK_SIZE_GIB}Gi" \
    --ssh-key "${SSH_KEY}.pub" \
    --user "$GUEST_USER" \
    --port "${SSH_PORT}:22" \
    "${launcher_args[@]}" 2>&1) || true
echo "$out"
assert_contains "create: succeeds"        "created" "$out"
assert_contains "create: shows name"      "$VM_NAME" "$out"
assert_contains "create: start hint"      "podvirt start" "$out"
assert_contains "create: disk resized"    "size: ${DISK_SIZE_GIB}Gi" "$out"

# Every later step depends on this VM; don't let a later create mask the failure.
if [[ $FAIL -gt 0 ]]; then
    echo ""
    echo "create failed; aborting"
    exit 1
fi

if [[ -f "${VM_DATA_DIR}/disks/containerdisk.qcow2" ]]; then
    pass "create: per-VM writable disk created"
else
    fail "create: per-VM writable disk missing at ${VM_DATA_DIR}/disks/containerdisk.qcow2"
fi

# ── 2. Duplicate create should fail ───────────────────────────────────────────
echo ""
echo "--- Duplicate create (should fail) ---"
out=$("$BINARY" create --name "$VM_NAME" --image "$IMAGE" 2>&1 || true)
echo "$out"
assert_contains "create: duplicate rejected" "already exists" "$out"

# ── 3. List (created, not yet started) ────────────────────────────────────────
echo ""
echo "--- List ---"
out=$("$BINARY" list 2>&1) || true
echo "$out"
assert_contains "list: VM appears" "$VM_NAME" "$out"

# ── 4. Start ──────────────────────────────────────────────────────────────────
echo ""
echo "--- Start ---"
out=$("$BINARY" start "$VM_NAME" 2>&1) || true
echo "$out"
assert_contains "start: succeeds" "$VM_NAME" "$out"

# ── 5. Boot: domain reaches running and the container stays up ───────────────
echo ""
echo "--- Boot (waiting up to ${BOOT_TIMEOUT}s for domain to run) ---"
booted=false
for (( waited = 0; waited < BOOT_TIMEOUT; waited += 5 )); do
    state=$(container_state)
    if [[ "$state" != "running" ]]; then
        echo "container is '$state' after ${waited}s"
        break
    fi
    if "$BINARY" status "$VM_NAME" 2>&1 | grep -q "Domain state: running"; then
        booted=true
        break
    fi
    sleep 5
done
if $booted; then
    pass "boot: domain running after ${waited}s"
else
    fail "boot: domain did not reach running (container: $(container_state))"
fi

# ── 6. Guest reachable over SSH ───────────────────────────────────────────────
echo ""
echo "--- Guest SSH (waiting up to ${SSH_TIMEOUT}s) ---"
ssh_ok=false
if $booted; then
    for (( waited = 0; waited < SSH_TIMEOUT; waited += 10 )); do
        if guest_ssh true 2>/dev/null; then
            ssh_ok=true
            break
        fi
        if [[ "$(container_state)" != "running" ]]; then
            echo "container exited while waiting for SSH"
            break
        fi
        sleep 10
    done
fi
if $ssh_ok; then
    pass "ssh: guest reachable after ${waited}s"

    out=$(guest_ssh 'grep ^ID= /etc/os-release; cat /etc/machine-id; lsblk -bndo SIZE /dev/vda' 2>&1) || true
    echo "$out"
    assert_contains "guest: running Fedora" "ID=fedora" "$out"

    disk_bytes=$(echo "$out" | tail -1)
    if [[ "$disk_bytes" =~ ^[0-9]+$ ]] && (( disk_bytes >= DISK_SIZE_GIB * 1024 * 1024 * 1024 )); then
        pass "guest: root disk resized to ${DISK_SIZE_GIB}Gi"
    else
        fail "guest: root disk is '${disk_bytes}' bytes, expected >= ${DISK_SIZE_GIB}Gi"
    fi

    # virt-launcher receives the VM's stable UUID via --uid; the guest's
    # machine-id is seeded from the SMBIOS UUID on first boot.
    vm_uid=$(podman inspect "$CONTAINER" --format '{{join .Config.Cmd " "}}' 2>/dev/null \
        | sed -nE 's/.*--uid ([0-9a-f-]+).*/\1/p' | tr -d '-')
    assert_contains "guest: stable domain UUID" "$vm_uid" "$out"

    out=$(timeout 60 "$BINARY" ssh "$VM_NAME" --identity "$SSH_KEY" -- echo podvirt-ssh-ok </dev/null 2>&1) || true
    assert_contains "podvirt ssh: runs remote command" "podvirt-ssh-ok" "$out"
else
    fail "ssh: guest not reachable on port ${SSH_PORT}"
fi

# Capture logs now, before stop/delete remove the container.
if ! $booted || ! $ssh_ok; then
    dump_diagnostics
    DIAGNOSED=true
fi

# ── 7. List / status while running ────────────────────────────────────────────
echo ""
echo "--- List (after start) ---"
out=$("$BINARY" list 2>&1) || true
echo "$out"
assert_contains "list: VM still appears" "$VM_NAME" "$out"
assert_contains "list: VM running" "running" "$(echo "$out" | grep -- "$VM_NAME")"

echo ""
echo "--- Status ---"
out=$("$BINARY" status "$VM_NAME" 2>&1) || true
echo "$out"
assert_contains "status: shows VM name" "$VM_NAME" "$out"
assert_contains "status: container running" "Container: *running" "$out"

# ── 8. List JSON / YAML output ────────────────────────────────────────────────
echo ""
echo "--- List --output json ---"
out=$("$BINARY" list --output json 2>&1) || true
echo "$out"
assert_contains "list json: contains VM name" "$VM_NAME" "$out"

echo ""
echo "--- List --output yaml ---"
out=$("$BINARY" list --output yaml 2>&1) || true
echo "$out"
assert_contains "list yaml: contains VM name" "$VM_NAME" "$out"

# ── 9. Stop ───────────────────────────────────────────────────────────────────
echo ""
echo "--- Stop ---"
out=$("$BINARY" stop "$VM_NAME" 2>&1) || true
echo "$out"
assert_contains "stop: succeeds" "$VM_NAME" "$out"
state=$(container_state)
if [[ "$state" != "running" ]]; then
    pass "stop: container no longer running ($state)"
else
    fail "stop: container still running"
fi

# ── 10. Delete ────────────────────────────────────────────────────────────────
echo ""
echo "--- Delete ---"
out=$("$BINARY" delete "$VM_NAME" --force 2>&1) || true
echo "$out"
assert_contains "delete: succeeds" "$VM_NAME" "$out"
if [[ ! -e "$VM_DATA_DIR" ]]; then
    pass "delete: per-VM data removed"
else
    fail "delete: per-VM data still present at $VM_DATA_DIR"
fi

# ── 11. List after delete ─────────────────────────────────────────────────────
echo ""
echo "--- List (after delete) ---"
out=$("$BINARY" list 2>&1) || true
echo "$out"
assert_not_contains "list: VM gone after delete" "$VM_NAME" "$out"

# ── 12. Start non-existent VM ────────────────────────────────────────────────
echo ""
echo "--- Start non-existent VM (should fail) ---"
out=$("$BINARY" start "no-such-vm-$$" 2>&1 || true)
echo "$out"
assert_contains "start: non-existent VM rejected" "not found" "$out"

# ── Summary ───────────────────────────────────────────────────────────────────
echo ""
echo "================================================"
printf ' Results: \033[32m%d passed\033[0m, \033[31m%d failed\033[0m\n' "$PASS" "$FAIL"
echo "================================================"

[[ $FAIL -eq 0 ]]
