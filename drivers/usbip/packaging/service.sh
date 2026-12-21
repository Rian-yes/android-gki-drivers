#!/system/bin/sh
# service.sh - KernelSU / Magisk late_start service for USB/IP modules

MODDIR="${0%/*}"
KMOD="$MODDIR/modules"
LOG="/data/local/tmp/usbip_load.log"

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$LOG"; }
: > "$LOG"
log "usbip service starting..."

# Wait for system boot completion
n=0
while [ "$(getprop sys.boot_completed)" != "1" ] && [ $n -lt 120 ]; do
    sleep 2
    n=$((n+1))
done

if [ -f "$KMOD/usbip-core.ko" ] && ! lsmod | grep -q "^usbip_core "; then
    log "Inserting usbip-core.ko..."
    /system/bin/insmod "$KMOD/usbip-core.ko" 2>> "$LOG" || true
fi

if [ -f "$KMOD/vhci-hcd.ko" ] && ! lsmod | grep -q "^vhci_hcd "; then
    log "Inserting vhci-hcd.ko..."
    /system/bin/insmod "$KMOD/vhci-hcd.ko" 2>> "$LOG" || true
fi

if [ -f "$MODDIR/sepolicy.rule" ] && command -v ksud >/dev/null 2>&1; then
    ksud sepolicy apply "$MODDIR/sepolicy.rule" 2>> "$LOG" || true
fi

if lsmod | grep -q "^vhci_hcd "; then
    log "vhci_hcd loaded successfully."
else
    log "Warning: vhci_hcd not present in lsmod."
fi

log "usbip service finished."
