# USB/IP (`usbip-core.ko` & `vhci-hcd.ko`) Device Probe & Build Notes

Live probe results collected from the target device (`192.168.1.5` via Termux SSH + `su 0`) to evaluate adding `usbip-core.ko` and `vhci-hcd.ko` for sharing Windows USB devices (`usbipd-win`) to Android.

---

## 1. Device & Kernel Fingerprint

| Metric | Observed Value |
| :--- | :--- |
| **Device Model** | `SM-A356E` (Samsung Galaxy A35 5G) |
| **Kernel Release (`uname -r`)** | `5.15.153-android13-3-28444519` |
| **Kernel Version (`/proc/version`)** | `Linux version 5.15.153-android13-3-28444519 (dpi@SWDK6005) (Android (8490178, based on r450784d) clang version 14.0.6, LLD 14.0.6) #1 SMP PREEMPT Mon Feb 3 18:37:26 KST 2025` |
| **Reference ACK Target** | `android13-5.15` @ `e787d6ac4af04c06a0120ad773820d43f9b851a9` (matches `device-profile.txt`) |
| **Clang Version** | `clang-r450784d` |

---

## 2. Kernel Config Flags (`/proc/config.gz`)

| Config Flag | Value | Notes |
| :--- | :--- | :--- |
| `CONFIG_MODULES` | `y` | Loadable kernel modules enabled |
| `CONFIG_MODVERSIONS` | `y` | Requires matching `Module.symvers` (`module_layout` & symbol CRCs) |
| `CONFIG_DEBUG_INFO_BTF` | `y` | Requires `pahole` / BTF enabled in build |
| `CONFIG_LTO` / `CONFIG_LTO_CLANG_THIN` | `y` | ThinLTO (`CONFIG_LTO_CLANG_FULL` & `CONFIG_LTO_NONE` not set) |
| `CONFIG_MODULE_SIG` | `y` | Module signing configured (`sha1`) |
| `CONFIG_MODULE_SIG_FORCE` | not set | Unsigned out-of-tree `.ko` modules are allowed |
| `CONFIG_USB_SUPPORT` | `y` | USB subsystem enabled |
| `CONFIG_USB` | `y` | `usbcore` built-in |
| `CONFIG_USB_XHCI_HCD` | `y` | xHCI host controller built-in |
| `CONFIG_USBIP_CORE` | not set | USB/IP is **not** built into the stock kernel |

---

## 3. Existing Modules & Userspace Binaries

- **Loaded modules (`lsmod | grep -iE "usbip|vhci"`):** Only `hci_vhci` (`24576`) is loaded (Bluetooth virtual HCI, unrelated to USB/IP).
- **On-disk `.ko` search (`/vendor/lib/modules`, `/system`, `/odm`, `/product`):** No `usbip` or `vhci-hcd` `.ko` files found.
- **Userspace `usbip` CLI (`which usbip`):** Not present in `PATH`.

---

## 4. KMI Symbol Verification (`/proc/kallsyms`)

All 34 checked `__ksymtab_*` symbols required by `usbip-core.ko` and `vhci-hcd.ko` are exported by the running kernel:

- **USB HCD / URB / Hub:**
  - `usb_create_hcd`, `usb_add_hcd`, `usb_remove_hcd`, `usb_put_hcd`
  - `usb_hcd_giveback_urb`, `usb_hcd_link_urb_to_ep`, `usb_hcd_unlink_urb_from_ep`, `usb_hcd_check_unlink_urb`
  - `usb_hcd_poll_rh_status`, `usb_hcd_resume_root_hub`, `usb_hub_clear_tt_buffer`, `usb_disabled`
  - `usb_get_dev`, `usb_put_dev`, `usb_alloc_urb`, `usb_free_urb`, `usb_submit_urb`, `usb_unlink_urb`, `usb_kill_urb`
  - `usb_lock_device_for_reset`, `usb_reset_device`
- **Platform Driver / Device & Sysfs:**
  - `__platform_driver_register` (via `platform_driver_register`), `platform_driver_unregister`
  - `platform_device_register_full`, `platform_device_unregister`
  - `sysfs_create_group`, `sysfs_remove_group`
- **Sockets & Kernel Threads:**
  - `kernel_recvmsg`, `kernel_sendmsg`, `sockfd_lookup`, `sock_release`
  - `kthread_create_on_node`, `kthread_stop`, `wake_up_process`

---

## 5. Build & Deployment Summary

1. **Kernel Modules (in-tree source compiled out-of-tree):**
   - Enable `CONFIG_USBIP_CORE=m` and `CONFIG_USBIP_VHCI_HCD=m` on ACK `android13-5.15` (`e787d6ac4af04c06a0120ad773820d43f9b851a9`) with `clang-r450784d`, `LTO_CLANG_THIN=y`, `DEBUG_INFO_BTF=y`.
   - Stage `drivers/usb-f-hid-fido2/f_hid_fix/Module.symvers` so `MODVERSIONS` CRCs match `SM-A356E`.
   - Build `make ARCH=arm64 LLVM=1 LLVM_IAS=1 M=drivers/usb/usbip modules` to produce `usbip-core.ko` and `vhci-hcd.ko`.
2. **Userspace Client:**
   - Cross-compile or build an `aarch64` `usbip` client binary (`tools/usb/usbip` or via Termux) to connect to `usbipd-win` on Windows.
3. **On-Device Loading:**
   - Copy `usbip-core.ko` and `vhci-hcd.ko` to `/data/vendor/fw/`, run `chown root:root`, `chmod 644`, `/system/bin/restorecon`, then `insmod` `usbip-core.ko` followed by `vhci-hcd.ko`.
   - Note: Attached Windows USB devices still require their corresponding USB class driver (e.g. `usbhid`, `usb-storage`, `cdc_acm`) to be built-in or loaded as a `.ko`.
