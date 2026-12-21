#!/system/bin/sh
# soft-reboot-vold.sh - Stop Zygote/system_server, ensure fstab overlay, restart vold, then start Zygote.
# Note: Only intended for late-load / ephemeral root where vold started before post-fs-data.sh.

MODDIR="${0%/*}"

# 1) Stop Android framework (zygote + system_server) while keeping init/sshd/KernelSU alive
stop zygote_secondary 2>/dev/null || true
stop zygote 2>/dev/null || true
sleep 2

# 2) Ensure vendor fstab overlay is bind-mounted
if [ -x "$MODDIR/post-fs-data.sh" ]; then
    "$MODDIR/post-fs-data.sh"
fi

# 3) Restart vold while system_server is down so it re-parses /vendor/etc/fstab.*
setprop ctl.restart vold
sleep 2

# 4) Start Android framework back up
start zygote 2>/dev/null || true
start zygote_secondary 2>/dev/null || true
