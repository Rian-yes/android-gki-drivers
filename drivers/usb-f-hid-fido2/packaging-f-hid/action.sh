#!/system/bin/sh
# action.sh - Toggle FIDO2 User Presence mode (auto <-> manual) and show status
MODDIR="${0%/*}"
MODE_FILE="$MODDIR/fido_mode"
COMBO_FILE="$MODDIR/fido_combo"
BIN="$MODDIR/bin/fido_key"
LOG="/data/local/tmp/f_hid_action.log"

CUR_MODE="auto"
if [ -f "$MODE_FILE" ]; then
    READ_MODE=$(cat "$MODE_FILE" 2>/dev/null | tr -d ' \r\n')
    [ "$READ_MODE" = "manual" ] && CUR_MODE="manual"
fi

COMBO="power+voldown"
if [ -f "$COMBO_FILE" ]; then
    READ_COMBO=$(cat "$COMBO_FILE" 2>/dev/null | tr -cd 'a-z+')
    [ -n "$READ_COMBO" ] && COMBO="$READ_COMBO"
fi

if [ "$CUR_MODE" = "auto" ]; then
    NEW_MODE="manual"
    DESC="MANUAL ($COMBO)"
else
    NEW_MODE="auto"
    DESC="AUTO-TOUCH"
fi

echo "$NEW_MODE" > "$MODE_FILE"

{
    echo "=== FIDO2 Security Key Mode Switched ($(date)) ==="
    echo "Previous Mode : $CUR_MODE"
    echo "Current Mode  : $NEW_MODE ($DESC)"
    echo "Touch Combo   : $COMBO"
    echo ""

    if [ -x "$BIN" ]; then
        pkill -f "$BIN" 2>/dev/null || true
        sleep 0.2
        nohup "$BIN" --touch="$NEW_MODE" --combo="$COMBO" --composite=true daemon >> /data/local/tmp/fido_key.log 2>&1 &
        sleep 0.3
        PID=$(pgrep -f "$BIN" | head -n 1)
        echo "Daemon PID    : ${PID:-not running}"
    else
        echo "Warning: $BIN not found or not executable"
    fi

    echo ""
    echo "--- Loaded Modules ---"
    lsmod | grep -E "usb_f_hid|f_hid" 2>&1 || echo "No out-of-tree f_hid module in lsmod"
    echo "--- Character Devices (/dev/hidg*) ---"
    ls -la /dev/hidg* 2>&1 || echo "No /dev/hidg* devices currently bound"
} > "$LOG"

cat "$LOG"
