#!/system/bin/sh
# verify-fido-support.sh - Read-only FIDO2 / usb_f_hid_fix compatibility verifier.
#
# Probes a rooted Android device to verify whether the parameterized GitHub
# Actions workflow (.github/workflows/build-f-hid.yml) can build a working
# usb_f_hid_fix.ko, create /dev/hidg0, and run the native fido_key daemon.
#
# Changes NOTHING on the device. Run as root:
#   su -c "sh verify-fido-support.sh"

OUT="./fido-device-profile.txt"
say() { echo "$*"; }
kv()  { printf '%-24s %s\n' "$1" "$2"; }

if [ "$(id -u)" != "0" ]; then
  echo "Run as root: su -c \"sh $0\""
  exit 1
fi

for p in /data/data/com.termux/files/usr/bin /system/bin /system/xbin; do
  case ":$PATH:" in *":$p:"*) ;; *) [ -d "$p" ] && PATH="$PATH:$p";; esac
done
export PATH
CURL=""
command -v curl >/dev/null 2>&1 && CURL=curl
[ -z "$CURL" ] && [ -x /data/data/com.termux/files/usr/bin/curl ] && CURL=/data/data/com.termux/files/usr/bin/curl

: > "$OUT"
say "=== Android GKI FIDO2 / usb_f_hid_fix Verifier ==="
say ""

# ---------------------------------------------------------------- 1. Kernel
KREL="$(uname -r)"
KVER="$(printf '%s' "$KREL" | cut -d- -f1)"
KHASH="$(printf '%s' "$KREL" | tr '-' '\n' | grep -E '^g[0-9a-f]{7,}$' | head -1 | sed 's/^g//')"
KBRANCH="$(printf '%s' "$KREL" | tr '-' '\n' | grep -E '^android[0-9]+$' | head -1)"
MAJMIN="$(printf '%s' "$KVER" | cut -d. -f1,2)"
KMAJ="${MAJMIN%%.*}"; KMIN="${MAJMIN##*.}"

IS_GKI=yes
[ "$KMAJ" -lt 5 ] 2>/dev/null && IS_GKI=no
[ "$KMAJ" -eq 5 ] 2>/dev/null && [ "$KMIN" -lt 10 ] 2>/dev/null && IS_GKI=no

ACK_BRANCH="unknown"
[ -n "$KBRANCH" ] && ACK_BRANCH="${KBRANCH}-${MAJMIN}"

kv "kernel_release" "$KREL"
kv "kernel_version" "$KVER"
kv "commit_short"   "${KHASH:-<none>}"
kv "ack_branch"     "$ACK_BRANCH"
kv "gki_kernel"     "$IS_GKI ($MAJMIN)"

COMMIT_OK=no
if [ -n "$KHASH" ] && [ -n "$CURL" ]; then
  CODE="$($CURL -s -o /dev/null -w '%{http_code}' "https://android.googlesource.com/kernel/common/+/$KHASH" 2>/dev/null)"
  [ "$CODE" = "200" ] && COMMIT_OK=yes
  kv "commit_public" "$COMMIT_OK (HTTP $CODE)"
else
  kv "commit_public" "SKIPPED (no curl or no git hash)"
fi

{
  echo "# fido-device-profile.txt"
  echo "KERNEL_RELEASE=$KREL"
  echo "ACK_BRANCH=$ACK_BRANCH"
  echo "COMMIT_SHORT=$KHASH"
  echo "COMMIT_PUBLIC=$COMMIT_OK"
} >> "$OUT"
say ""

# ---------------------------------------------------------------- 2. Config
CFG=/proc/config.gz
has_y() { zcat "$CFG" 2>/dev/null | grep -qE "^$1=y"; }
has_m() { zcat "$CFG" 2>/dev/null | grep -qE "^$1=m"; }
get_cfg() {
  if has_y "$1"; then echo "y"
  elif has_m "$1"; then echo "m"
  else echo "n"
  fi
}

BLOCKERS=0
WARNINGS=0

if zcat "$CFG" >/dev/null 2>&1; then
  MODULES=$(get_cfg CONFIG_MODULES)
  MODVER=$(get_cfg CONFIG_MODVERSIONS)
  BTF=$(get_cfg CONFIG_DEBUG_INFO_BTF)
  LTOFULL=$(get_cfg CONFIG_LTO_CLANG_FULL)
  LTOTHIN=$(get_cfg CONFIG_LTO_CLANG_THIN)
  SIG=$(get_cfg CONFIG_MODULE_SIG_FORCE)
  GADGET=$(get_cfg CONFIG_USB_GADGET)
  CONFIGFS=$(get_cfg CONFIG_USB_CONFIGFS)
  FHID=$(get_cfg CONFIG_USB_CONFIGFS_F_HID)

  LTO_MODE="none"
  [ "$LTOTHIN" = "y" ] && LTO_MODE="thin"
  [ "$LTOFULL" = "y" ] && LTO_MODE="full"

  kv "CONFIG_MODULES"         "$MODULES"
  kv "CONFIG_MODVERSIONS"     "$MODVER"
  kv "CONFIG_DEBUG_INFO_BTF"  "$BTF"
  kv "LTO_MODE"               "$LTO_MODE (full=$LTOFULL thin=$LTOTHIN)"
  kv "MODULE_SIG_FORCE"       "$SIG"
  kv "CONFIG_USB_GADGET"      "$GADGET"
  kv "CONFIG_USB_CONFIGFS"    "$CONFIGFS"
  kv "CONFIG_USB_CONFIGFS_F_HID" "$FHID"

  [ "$MODULES" != "y" ] && { say "BLOCKER: CONFIG_MODULES is not enabled."; BLOCKERS=$((BLOCKERS+1)); }
  [ "$SIG" = "y" ]      && { say "BLOCKER: MODULE_SIG_FORCE=y (unsigned .ko rejected)."; BLOCKERS=$((BLOCKERS+1)); }
  [ "$GADGET" != "y" ] && [ "$GADGET" != "m" ] && { say "BLOCKER: CONFIG_USB_GADGET missing."; BLOCKERS=$((BLOCKERS+1)); }
  [ "$CONFIGFS" != "y" ] && [ "$CONFIGFS" != "m" ] && { say "BLOCKER: CONFIG_USB_CONFIGFS missing."; BLOCKERS=$((BLOCKERS+1)); }

  {
    echo "BTF=$BTF"
    echo "LTO=$LTO_MODE"
    echo "CONFIG_USB_CONFIGFS_F_HID=$FHID"
  } >> "$OUT"
else
  kv "config.gz" "NOT READABLE"
  BTF="y"; LTO_MODE="thin"
  WARNINGS=$((WARNINGS+1))
fi
say ""

# ---------------------------------------------------------------- 3. KMI Symbols
REQUIRED_SYMS="cdev_alloc cdev_device_add cdev_device_del usb_function_register usb_function_unregister usb_assign_descriptors usb_free_all_descriptors usb_ep_autoconfig usb_ep_queue usb_ep_dequeue usb_ep_enable usb_ep_disable usb_interface_id usb_string_id usb_put_function_instance device_initialize ida_alloc_range ida_free __class_create class_destroy config_group_init_type_name usb_gstrings_attach usb_copy_descriptors"

SYM_MISSING=0
SYM_TOTAL=0
if [ -r /proc/kallsyms ]; then
  if command -v awk >/dev/null 2>&1; then
    SYM_OUT=$(awk -v syms="$REQUIRED_SYMS" '
      BEGIN {
        n = split(syms, arr, /[ \t\r\n]+/)
        for (i = 1; i <= n; i++) {
          if (arr[i] != "") { need[arr[i]] = 1; total++ }
        }
      }
      {
        name = $3
        if (name ~ /^__ksymtab_/) {
          sub(/^__ksymtab_/, "", name)
          if (name in need) delete need[name]
        }
      }
      END {
        miss = 0
        for (s in need) { print "MISSING_SYM:" s; miss++ }
        print "SUMMARY:" (total - miss) "/" total ":" miss
      }
    ' /proc/kallsyms)
    for line in $SYM_OUT; do
      case "$line" in
        MISSING_SYM:*) say "WARNING: missing KMI symbol ${line#MISSING_SYM:}"; WARNINGS=$((WARNINGS+1)) ;;
        SUMMARY:*)
          REST="${line#SUMMARY:}"
          kv "kmi_symbols" "${REST%%:*} exported"
          SYM_MISSING="${REST##*:}"
          ;;
      esac
    done
  else
    for s in $REQUIRED_SYMS; do
      SYM_TOTAL=$((SYM_TOTAL+1))
      if ! grep -q "__ksymtab_${s}\$" /proc/kallsyms 2>/dev/null; then
        say "WARNING: missing KMI symbol $s"
        SYM_MISSING=$((SYM_MISSING+1))
        WARNINGS=$((WARNINGS+1))
      fi
    done
    kv "kmi_symbols" "$((SYM_TOTAL - SYM_MISSING))/$SYM_TOTAL exported"
  fi
else
  kv "kmi_symbols" "SKIPPED (/proc/kallsyms unreadable)"
  WARNINGS=$((WARNINGS+1))
fi

# ---------------------------------------------------------------- 4. UDC / ConfigFS / Nodes
UDC_LIST=$(ls /sys/class/udc 2>/dev/null | tr '\n' ' ')
kv "udc_controllers" "${UDC_LIST:-<none>}"
[ -z "$UDC_LIST" ] && { say "BLOCKER: No USB Device Controller found in /sys/class/udc."; BLOCKERS=$((BLOCKERS+1)); }

GADGET_PATH=""
for g in /config/usb_gadget/g1 /config/usb_gadget/*; do
  [ -d "$g/configs/b.1" ] && { GADGET_PATH="$g"; break; }
done
kv "configfs_gadget" "${GADGET_PATH:-<not found>}"
[ -z "$GADGET_PATH" ] && { say "BLOCKER: ConfigFS gadget (/config/usb_gadget/*/configs/b.1) not found."; BLOCKERS=$((BLOCKERS+1)); }

INPUT_CNT=$(ls /dev/input/event* 2>/dev/null | wc -l | tr -d ' ')
SEL=$(getenforce 2>/dev/null || echo unknown)
kv "selinux"           "$SEL"
kv "input_event_nodes" "$INPUT_CNT (for manual hardware-key touch)"
kv "hidg_nodes_now"    "$(ls /dev/hidg* 2>/dev/null | tr '\n' ' ' || echo '<none>')"
kv "root_adb_dir"      "$([ -d /data/adb ] && echo '/data/adb (Magisk/KernelSU ready)' || echo 'missing')"
{
  echo "SELINUX=$SEL"
  echo "UDC=$(printf '%s' "$UDC_LIST" | awk '{print $1}')"
  echo "CONFIGFS_GADGET=$GADGET_PATH"
} >> "$OUT"

say ""
say "=== VERDICT ==="
if [ "$IS_GKI" = "no" ]; then
  say "NOT GKI: Kernel $KVER is pre-GKI (< 5.10). Build against your device's vendor kernel source."
  BLOCKERS=$((BLOCKERS+1))
fi

if [ "$BLOCKERS" -gt 0 ]; then
  say "RESULT: BLOCKED ($BLOCKERS blocker(s), $WARNINGS warning(s)) — FIDO2 gadget module cannot work as-is."
elif [ "$WARNINGS" -gt 0 ] || [ "$SYM_MISSING" -gt 0 ]; then
  say "RESULT: LIKELY SUPPORTED WITH WARNINGS ($WARNINGS warning(s))."
else
  say "RESULT: FULLY SUPPORTED! This workflow can build usb_f_hid_fix.ko, create /dev/hidg0, and run fido_key."
fi

say ""
say "=== Recommended GitHub Actions Inputs (build-f-hid.yml) ==="
say "  kbranch : $ACK_BRANCH"
say "  kcommit : ${KHASH:-<fill from your kernel source>}"
say "  btf     : ${BTF:-y}"
say "  lto     : ${LTO_MODE:-thin}"
say "Saved profile to: $OUT"

exit "$BLOCKERS"
