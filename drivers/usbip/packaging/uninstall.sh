#!/system/bin/sh
# uninstall.sh - Stop host daemon and clean up runtime state on removal.

if [ -f /data/local/tmp/usbipd.pid ]; then
    kill "$(cat /data/local/tmp/usbipd.pid)" 2>/dev/null || true
fi
pkill -f "usbip daemon" 2>/dev/null || true
rm -f /data/local/tmp/usbip_load.log \
      /data/local/tmp/usbipd.pid \
      /data/local/tmp/usbipd.state \
      /data/local/tmp/usbipd.log \
      /data/local/tmp/usbip_mount.log 2>/dev/null || true
