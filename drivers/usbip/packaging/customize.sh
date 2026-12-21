#!/system/bin/sh
# customize.sh - KernelSU / Magisk installer for GKI USB/IP (usbip-core + vhci-hcd + usbip CLI)

ui_print "****************************************"
ui_print " GKI USB/IP Client (vhci-hcd + usbip)"
ui_print "****************************************"

ui_print "- Setting permissions..."
set_perm_recursive "$MODPATH" 0 0 0755 0644
for f in "$MODPATH/service.sh" "$MODPATH/action.sh" "$MODPATH/uninstall.sh" \
         "$MODPATH/bin/usbip" "$MODPATH/system/bin/usbip"; do
    [ -f "$f" ] && set_perm "$f" 0 0 0755
done

ui_print "- Installation complete!"
ui_print "  Open KernelSU WebUI or run as root:"
ui_print "    usbip list -r <windows-ip>"
ui_print "    usbip attach -r <windows-ip> -b <busid>"
