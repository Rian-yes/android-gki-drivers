#!/system/bin/sh
# uninstall.sh - Clean up USB/IP module runtime logs on removal.

rm -f /data/local/tmp/usbip_load.log 2>/dev/null || true
