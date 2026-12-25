#!/system/bin/sh
# action.sh - Show live Client + Host USB/IP status in KernelSU / Magisk Manager

MODDIR="${0%/*}"
BIN="$MODDIR/bin/usbip"
[ -x /system/bin/usbip ] && BIN="/system/bin/usbip"

echo "=== USB/IP Studio Status ($(date)) ==="
echo "--- Loaded Modules ---"
lsmod | grep -E "usbip_core|vhci_hcd|usbip_host" 2>&1 || echo "USB/IP modules not loaded"

echo ""
echo "--- Summary ---"
if [ -x "$BIN" ]; then
    "$BIN" status --json=false 2>&1 || true
    echo ""
    echo "--- Client Ports ---"
    "$BIN" port 2>&1 || true
    echo ""
    echo "--- Local OTG Devices (Host Mode) ---"
    "$BIN" host list 2>&1 || true
else
    echo "usbip binary not found"
fi
