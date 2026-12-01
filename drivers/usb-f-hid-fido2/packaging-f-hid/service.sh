#!/system/bin/sh
# service.sh - Magisk/KernelSU late_start service for Patched USB HID Gadget & FIDO2 Daemon

MODDIR="${0%/*}"
KMOD="$MODDIR/modules"
LOG="/data/local/tmp/f_hid_load.log"

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$LOG"; }
: > "$LOG"
log "f_hid_fix service starting..."

# 1) Wait for system boot completion
n=0
while [ "$(getprop sys.boot_completed)" != "1" ] && [ $n -lt 120 ]; do
    sleep 2
    n=$((n+1))
done

# 2) Load patched kernel module
if [ -f "$KMOD/usb_f_hid_fix.ko" ]; then
    log "Inserting usb_f_hid_fix.ko..."
    insmod "$KMOD/usb_f_hid_fix.ko" 2>> "$LOG" || true
fi

if [ -f "$KMOD/usb_f_hid.ko" ] && ! lsmod | grep -qE "usb_f_hid_fix|usb_f_hid"; then
    log "Inserting usb_f_hid.ko..."
    insmod "$KMOD/usb_f_hid.ko" 2>> "$LOG" || true
fi

# 3) Read persisted mode & touch combo
MODE_FILE="$MODDIR/fido_mode"
COMBO_FILE="$MODDIR/fido_combo"
MODE="auto"
COMBO="power+voldown"

if [ -f "$MODE_FILE" ]; then
    READ_MODE=$(cat "$MODE_FILE" 2>/dev/null | tr -d ' \r\n')
    [ "$READ_MODE" = "manual" ] || [ "$READ_MODE" = "auto" ] && MODE="$READ_MODE"
else
    echo "$MODE" > "$MODE_FILE"
fi

if [ -f "$COMBO_FILE" ]; then
    READ_COMBO=$(cat "$COMBO_FILE" 2>/dev/null | tr -cd 'a-z+')
    [ -n "$READ_COMBO" ] && COMBO="$READ_COMBO"
else
    echo "$COMBO" > "$COMBO_FILE"
fi

# 4) Start native FIDO2 daemon
if lsmod | grep -qE "usb_f_hid"; then
    log "Patched USB HID driver loaded successfully!"
    if [ -x "$MODDIR/bin/fido_key" ]; then
        log "Starting native fido_key daemon (mode=$MODE, combo=$COMBO)..."
        pkill -f "$MODDIR/bin/fido_key" 2>/dev/null || true
        nohup "$MODDIR/bin/fido_key" --touch="$MODE" --combo="$COMBO" --composite=true daemon >> /data/local/tmp/fido_key.log 2>&1 &
    fi
else
    log "Warning: Module insertion reported error or already built-in."
fi

log "Service finished."
