#!/system/bin/sh
# action.sh - Show USB/IP module & vhci_hcd port status in KernelSU / Magisk Manager

MODDIR="${0%/*}"
BIN="$MODDIR/bin/usbip"
[ -x /system/bin/usbip ] && BIN="/system/bin/usbip"

echo "=== GKI USB/IP Status ($(date)) ==="
echo "--- Loaded Modules ---"
lsmod | grep -E "usbip_core|vhci_hcd" 2>&1 || echo "USB/IP modules not loaded"

echo ""
echo "--- Virtual Ports ---"
if [ -x "$BIN" ]; then
    "$BIN" port 2>&1 || true
else
    echo "usbip binary not found"
fi
