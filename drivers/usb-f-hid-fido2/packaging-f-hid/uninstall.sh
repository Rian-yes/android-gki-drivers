#!/system/bin/sh
# uninstall.sh - Clean up module runtime files on removal.
# Kernel modules are not rmmod'd on the live kernel; a reboot cleanly reverts them.

MODDIR="${0%/*}"
pkill -f "fido_key" 2>/dev/null || true
rm -f "$MODDIR/fido_mode" "$MODDIR/fido_combo" "$MODDIR/load.log" /data/local/tmp/f_hid_load.log /data/local/tmp/f_hid_action.log /data/local/tmp/fido_key.log 2>/dev/null || true
