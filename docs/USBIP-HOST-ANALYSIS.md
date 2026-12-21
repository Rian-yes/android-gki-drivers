# Android USB/IP Host (`usbip-host.ko`) KMI Analysis

Analysis of running Android as a USB/IP **server** (`usbip-host.ko`, Android OTG → Windows `usbip-win2`) on `SM-A356E` (`5.15.153-android13-3-28444519`).

---

## 1. KMI Symbol Check (`/proc/kallsyms`)

Checked `__ksymtab_*` on the live kernel:

| Symbol | Status in GKI 5.15 KMI | Notes |
| :--- | :--- | :--- |
| `usb_register_device_driver` | **Missing** | Required by upstream `drivers/usb/usbip/stub_main.c` |
| `usb_deregister_device_driver` | **Missing** | Required by upstream `drivers/usb/usbip/stub_main.c` |
| `usb_register_driver` | Exported | Interface-level driver registration (`struct usb_driver`) |
| `usb_deregister` | Exported | Interface-level driver deregistration |
| `usb_driver_claim_interface` | Exported | Needed to claim sibling interfaces on composite devices |
| `usb_driver_release_interface` | Exported | Interface release |
| `usb_set_configuration` | Exported | — |
| `usb_clear_halt` / `usb_set_interface` / `usb_reset_device` | Exported | — |
| `bus_for_each_dev` / `driver_create_file` / `driver_remove_file` | Exported | — |

Because `usb_register_device_driver` and `usb_deregister_device_driver` are not exported in the GKI 5.15 KMI, an unmodified upstream `usbip-host.ko` fails `insmod` with `Unknown symbol usb_register_device_driver (err -2)`.

---

## 2. Porting Requirements (`usb_register_driver` Workaround)

If `usbip-host.ko` is ported in the future, `stub_main.c` must be rewritten from a `usb_device_driver` to a `usb_driver`:
1. **Per-interface binding:** `usb_register_driver()` binds per `<busid>:<cfg>.<intf>` (using `id_table` / sysfs `new_id`) rather than whole-device `<busid>`.
2. **Composite devices:** `probe()` must claim sibling interfaces with `usb_driver_claim_interface()` and `disconnect()` must guard against double-free / `list_del` corruption when multiple interfaces unbind during `rmmod`.
3. **Android USB Host HAL:** `usbipd` must unbind any existing Android kernel class driver from the target interface before binding `usbip-host`.
4. **Scope limitation:** Only external USB devices plugged into Android's USB-C OTG port can be shared; internal phone hardware (camera, modem, internal UFS) is not on an external USB host hub.
