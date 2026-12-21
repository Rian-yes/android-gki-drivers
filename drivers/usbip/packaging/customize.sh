#!/system/bin/sh
# customize.sh - KernelSU / Magisk installer for GKI USB/IP (usbip-core + vhci-hcd + usbip CLI)

ui_print "****************************************"
ui_print " GKI USB/IP Client (vhci-hcd + usbip)"
ui_print "****************************************"

ui_print "- Patching vendor fstab overlay for vold (vhci_hcd.0)..."
mkdir -p "$MODPATH/system/vendor/etc"
for f in /vendor/etc/fstab.*; do
    [ -f "$f" ] || continue
    if grep -q "voldmanaged=usb:auto" "$f"; then
        base="${f##*/}"
        cp "$f" "$MODPATH/system/vendor/etc/$base"
        if ! grep -q "vhci_hcd.0" "$MODPATH/system/vendor/etc/$base"; then
            printf '\n# USB/IP virtual host controller\n/devices/platform/vhci_hcd.0*                auto    vfat    default    voldmanaged=usb:auto\n' >> "$MODPATH/system/vendor/etc/$base"
            ui_print "  -> Patched $base for vold"
        fi
    fi
done

ui_print "- Setting permissions..."
set_perm_recursive "$MODPATH" 0 0 0755 0644
for f in "$MODPATH/post-fs-data.sh" "$MODPATH/soft-reboot-vold.sh" "$MODPATH/service.sh" "$MODPATH/action.sh" "$MODPATH/uninstall.sh" \
         "$MODPATH/bin/usbip" "$MODPATH/system/bin/usbip"; do
    [ -f "$f" ] && set_perm "$f" 0 0 0755
done

ui_print "- Installation complete! Reboot to load usbip-core.ko & vhci-hcd.ko."
ui_print "  Then run as root: usbip list -r <windows-ip>"
ui_print "                    usbip attach -r <windows-ip> -b <busid>"
