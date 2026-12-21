#!/system/bin/sh
# post-fs-data.sh - Bind-mount patched vendor fstab before vold starts.
# If executed after boot (KernelSU late-load), trigger soft-reboot-vold.sh once.

MODDIR="${0%/*}"
PATCHED=0

for f in "$MODDIR"/system/vendor/etc/fstab.*; do
    [ -f "$f" ] || continue
    base="${f##*/}"
    if [ -f "/vendor/etc/$base" ] && ! grep -q "vhci_hcd.0" "/vendor/etc/$base"; then
        chcon --reference="/vendor/etc/$base" "$f" 2>/dev/null || chcon u:object_r:vendor_configs_file:s0 "$f" 2>/dev/null || true
        if mount --bind "$f" "/vendor/etc/$base" 2>/dev/null; then
            PATCHED=1
        fi
    fi
done

if [ "$PATCHED" = "1" ] && [ "$(getprop sys.boot_completed)" = "1" ] && [ -x "$MODDIR/soft-reboot-vold.sh" ]; then
    nohup /system/bin/sh "$MODDIR/soft-reboot-vold.sh" >/dev/null 2>&1 &
fi
