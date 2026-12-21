#!/system/bin/sh
# post-fs-data.sh - Bind-mount patched vendor fstab before vold starts (works even without KSU metamodule)
MODDIR="${0%/*}"
for f in "$MODDIR"/system/vendor/etc/fstab.*; do
    [ -f "$f" ] || continue
    base="${f##*/}"
    if [ -f "/vendor/etc/$base" ] && ! grep -q "vhci_hcd.0" "/vendor/etc/$base"; then
        chcon --reference="/vendor/etc/$base" "$f" 2>/dev/null || chcon u:object_r:vendor_configs_file:s0 "$f" 2>/dev/null || true
        mount --bind "$f" "/vendor/etc/$base" 2>/dev/null || true
    fi
done
