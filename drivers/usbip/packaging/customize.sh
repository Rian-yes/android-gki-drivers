#!/system/bin/sh
# customize.sh - KernelSU / Magisk installer for USB/IP Studio (Client + Host)

ui_print "****************************************"
ui_print " USB/IP Studio (Client + Host Mode)"
ui_print "****************************************"

ui_print "- Setting permissions..."
set_perm_recursive "$MODPATH" 0 0 0755 0644
for f in "$MODPATH/service.sh" "$MODPATH/action.sh" "$MODPATH/uninstall.sh" \
         "$MODPATH/bin/usbip" "$MODPATH/system/bin/usbip" \
         "$MODPATH/bin/usbipd" "$MODPATH/system/bin/usbipd"; do
    [ -f "$f" ] && set_perm "$f" 0 0 0755
done

ui_print "- Modules included:"
for k in "$MODPATH"/modules/*.ko; do
    [ -f "$k" ] && ui_print "  * $(basename "$k")"
done

ui_print "- Installation complete!"
ui_print "  Open the KernelSU WebUI to use both:"
ui_print "   * Receive (Client): PC -> Android"
ui_print "   * Share   (Host):   Android OTG -> PC"
