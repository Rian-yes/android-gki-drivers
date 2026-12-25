#!/system/bin/sh
# service.sh - KernelSU / Magisk late_start service for USB/IP Client + Host

MODDIR="${0%/*}"
KMOD="$MODDIR/modules"
BIN="$MODDIR/bin/usbip"
LOG="/data/local/tmp/usbip_load.log"
PID_FILE="/data/local/tmp/usbipd.pid"
DAEMON_LOG="/data/local/tmp/usbipd.log"
AUTO_CONF="/data/local/tmp/usbip_autostart_host"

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

if [ -f "$KMOD/usbip-host.ko" ] && ! lsmod | grep -q "^usbip_host "; then
    log "Inserting usbip-host.ko..."
    /system/bin/insmod "$KMOD/usbip-host.ko" 2>> "$LOG" || true
fi

if [ -f "$MODDIR/sepolicy.rule" ] && command -v ksud >/dev/null 2>&1; then
    ksud sepolicy apply "$MODDIR/sepolicy.rule" 2>> "$LOG" || true
fi

# Optionally auto-start Host server (TCP :3240) if enabled in WebUI
if [ "$(cat "$AUTO_CONF" 2>/dev/null)" = "1" ] && [ -x "$BIN" ]; then
    if ! ( [ -f "$PID_FILE" ] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null ); then
        log "Auto-starting usbip daemon on 0.0.0.0:3240..."
        nohup "$BIN" daemon --listen 0.0.0.0:3240 --pid "$PID_FILE" --log "$DAEMON_LOG" >/dev/null 2>&1 &
    fi
fi

log "Loaded: $(lsmod | grep -E '^(usbip_core|vhci_hcd|usbip_host) ' | awk '{print $1}' | tr '\n' ' ')"
log "usbip service finished."
