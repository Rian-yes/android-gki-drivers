#!/system/bin/sh
# customize.sh - KernelSU / Magisk interactive volume-key installer for GKI USB HID Gadget Fix (FIDO2)

ui_print "****************************************"
ui_print " GKI USB HID Gadget Fix (FIDO2)"
ui_print "****************************************"

# Read a single Volume Up ("up") or Volume Down ("down") key press with timeout.
read_vol_key() {
    local line key=""
    local tmp="/data/local/tmp/.fido_vol_key"
    rm -f "$tmp"
    (
        timeout 15 getevent -lq 2>/dev/null | while IFS= read -r line; do
            case "$line" in
                *KEY_VOLUMEUP*DOWN*)
                    echo "up" > "$tmp"
                    break
                    ;;
                *KEY_VOLUMEDOWN*DOWN*)
                    echo "down" > "$tmp"
                    break
                    ;;
            esac
        done
    )
    if [ -f "$tmp" ]; then
        key=$(cat "$tmp")
        rm -f "$tmp"
    fi
    echo "$key"
}

ui_print ""
ui_print "- [Step 1/2] Select Default Verification Mode:"
ui_print "  [Vol+] = AUTO-TOUCH (Instant approval)"
ui_print "  [Vol-] = MANUAL (Hardware key touch)"
ui_print "  Waiting for key press (15s timeout -> auto)..."

MODE="auto"
VK=$(read_vol_key)
if [ "$VK" = "down" ]; then
    MODE="manual"
    ui_print "  -> Selected: MANUAL verification"
else
    MODE="auto"
    ui_print "  -> Selected: AUTO-TOUCH"
fi
echo "$MODE" > "$MODPATH/fido_mode"

ui_print ""
ui_print "- [Step 2/2] Select Golden Disc Touch Combination:"
ui_print "  [Vol+] = Confirm current option"
ui_print "  [Vol-] = Next option"

COMBOS="power+voldown volup+voldown volup voldown"
COMBO="power+voldown"
idx=1
for c in $COMBOS; do
    case "$c" in
        power+voldown) label="Power + Volume Down" ;;
        volup+voldown) label="Volume Up + Volume Down" ;;
        volup)         label="Volume Up only" ;;
        voldown)       label="Volume Down only" ;;
    esac
    ui_print "  Option $idx/4: $label ($c) — [Vol+] Confirm / [Vol-] Next"
    VK=$(read_vol_key)
    if [ "$VK" = "up" ] || [ -z "$VK" ]; then
        COMBO="$c"
        break
    fi
    COMBO="$c"
    idx=$((idx + 1))
done
ui_print "  -> Selected Touch Combo: $COMBO"
echo "$COMBO" > "$MODPATH/fido_combo"

ui_print ""
ui_print "- Setting permissions..."
set_perm_recursive "$MODPATH" 0 0 0755 0644
for f in "$MODPATH/service.sh" "$MODPATH/action.sh" "$MODPATH/uninstall.sh" "$MODPATH/bin/fido_key"; do
  [ -f "$f" ] && set_perm "$f" 0 0 0755
done

ui_print "- Installation complete! Reboot to start FIDO2 key automatically."
