# Android USB/IP Host (`usbip-host.ko`) KMI Analysis & GKI Port

Analysis and out-of-tree GKI 5.15 port of running Android as a USB/IP **server** (`usbip-host.ko`, Android OTG → Windows `usbip-win2`) on `SM-A356E` (`5.15.153-android13-3-28444519`).

> **Status:** Kernel module ported in [`drivers/usbip/host/`](../drivers/usbip/host/), built via [`.github/workflows/build-usbip.yml`](../.github/workflows/build-usbip.yml), and verified on live hardware (`insmod`, sysfs registration, `rmmod`, reload). Hardware OTG pass-through testing and an Android `usbipd` userspace server remain as next steps.

---

## 1. Live KMI Symbol Check (`/proc/kallsyms` vs `Module.symvers`)

Checked `__ksymtab_*` on the live kernel (`5.15.153-android13-3-28444519`):

| Symbol | Status in Live GKI 5.15 KMI | Status in Reference `Module.symvers` | Resolution |
| :--- | :--- | :--- | :--- |
| `usb_register_device_driver` | **Not exported (`NOEXP`)** | Present (`0xe38cd23a`) | Replaced with `usb_register()` (`struct usb_driver`) |
| `usb_deregister_device_driver` | **Not exported (`NOEXP`)** | Present (`0xdf118656`) | Replaced with `usb_deregister()` |
| `usb_hub_claim_port` | **Not exported (`NOEXP`)** | Present (`0x7563a505`) | Removed (all interfaces claimed via `usb_driver_claim_interface`) |
| `usb_hub_release_port` | **Not exported (`NOEXP`)** | Present (`0xf7c83a85`) | Removed |
| `sgl_alloc` | **Not exported (`NOEXP`)** | Present (`0x3a13f54a`) | Replaced with `stub_sgl_alloc()` (order-0 `alloc_page` + `sg_init_table`) |
| `sgl_free` | **Not exported (`NOEXP`)** | Present (`0x840342c6`) | Replaced with `stub_sgl_free()` (`__free_page` + `kfree`) |
| `usb_register_driver` / `usb_deregister` | Exported | Present | Interface-level driver registration (`struct usb_driver`) |
| `usb_driver_claim_interface` / `usb_driver_release_interface` | Exported | Present | Composite device sibling interface claiming |
| `usb_set_configuration` / `usb_set_interface` / `usb_clear_halt` / `usb_reset_device` | Exported | Present | — |
| `bus_for_each_dev` / `driver_create_file` / `driver_remove_file` / `sysfs_create_group` / `sysfs_remove_group` | Exported | Present | — |

All six `NOEXP` symbols exist in the reference `Module.symvers`, so an unmodified upstream `usbip-host.ko` compiles cleanly but fails `insmod` with `Unknown symbol ... (err -2)` on the live kernel.

---

## 2. Implemented Port Changes ([`drivers/usbip/host/`](../drivers/usbip/host/))

Full unified diff against ACK `e787d6ac4af0` `drivers/usb/usbip/` is saved in [`drivers/usbip/host/usbip_host_gki.patch`](../drivers/usbip/host/usbip_host_gki.patch).

1. **Interface-level `struct usb_driver` (`stub_dev.c`, `stub_main.c`):**
   - Converted `stub_driver` to `struct usb_driver` with a wildcard `id_table` (`{ .driver_info = 1 }`, intentionally omitting `MODULE_DEVICE_TABLE` so depmod/hotplug never auto-loads it).
   - `stub_probe()` strictly rejects any device not listed in `match_busid`, hubs, and devices attached on `vhci_hcd`.
   - Trailing whitespace/newlines are stripped in `match_busid_store()` and `rebind_store()` so shell `echo` works cleanly.
2. **Composite-safe claiming & teardown (`stub_dev.c`, `stub.h`):**
   - `stub_probe()` claims sibling interfaces in `udev->actconfig` via `usb_driver_claim_interface()` (rolls back and returns `-EBUSY` if a sibling is still bound to another driver).
   - Exposes `usbip_status`, `usbip_sockfd`, and `usbip_debug` on the primary interface only (`sysfs_create_group` / `sysfs_remove_group`).
   - Uses `kref` + a `stub_unloading` flag (`atomic_t`) so disconnect, manual unbind, composite multi-interface unbind, and `rmmod` (`usb_deregister()`) cannot double-free or corrupt lists (`CONFIG_DEBUG_LIST=y`).
3. **Self-unbind deadlock avoidance (`stub_rx.c`, `stub_dev.c`):**
   - Skips calling `usb_set_configuration()` synchronously inside `stub_rx` (which would unbind `stub_driver` itself and deadlock `kthread_stop(stub_rx)`).
   - Implements `.pre_reset` and `.post_reset` callbacks returning `0` so `usb_reset_device()` does not unbind `stub_driver`.
   - Fixes missing `mutex_lock(&sdev->ud.sysfs_lock)` on the `stub down` (`sockfd == -1`) branch in `usbip_sockfd_store()`.
4. **KMI-safe scatterlist helpers (`stub_main.c`, `stub_rx.c`):**
   - `stub_sgl_alloc()` / `stub_sgl_free()` use order-0 `alloc_page()` / `__free_page()` with a 64 MB sanity cap.
5. **Safe interface rebind (`stub_main.c`):**
   - Holds `usb_get_dev()` in `busid_priv->udev` and rebinds unbound interfaces via `device_attach(&intf->dev)` under `device_lock(&udev->dev)`.

---

## 3. Verification Results (`SM-A356E`, `5.15.153-android13-3-28444519`)

- **CI build:** Run `51761323161` succeeded (zero warnings/errors, ThinLTO + BTF + `modpost` clean).
- **Live load test (`/data/vendor/fw/usbip-host.ko`, `u:object_r:vendor_data_file:s0`):**
  - `insmod` succeeded (`usbip_host 40960`, depending on existing `usbip_core`).
  - `dmesg`: `usbcore: registered new interface driver usbip-host` / `usbip_host: usbip-host (GKI usb_driver port) registered`.
  - Sysfs present under `/sys/bus/usb/drivers/usbip-host/` (`bind`, `unbind`, `match_busid`, `rebind`, `new_id`, `remove_id`).
  - Clean `rmmod usbip_host` and reload `insmod` succeeded with zero warnings or errors.
- **Note on upstream `del_match_busid()`:** Writing `del <busid>` to an entry still in `STUB_BUSID_ADDED` state (never bound) leaves it in `match_busid` (upstream behavior; `rebind` sets `STUB_BUSID_OTHER` before deletion).

---

## 4. Remaining Work for End-to-End Sharing

1. **Android `usbipd` server daemon:** A userspace TCP server listening on port `3240` that handles `OP_REQ_DEVLIST` / `OP_REQ_IMPORT`, unbinds existing class drivers on all interfaces, adds `<busid>` to `match_busid`, binds `<busid>:<cfg>.0` to `usbip-host`, and writes the socket fd to `usbip_sockfd`.
2. **SELinux policy:** Reuse the `sepolicy.rule` pattern from client mode (`allow kernel ksu/su/magisk tcp_socket ...`) so `stub_rx`/`stub_tx` can read/write sockets passed from root.
3. **Hardware OTG test:** Plug an external USB device into Android's USB-C OTG port and test attaching from Windows (`usbip-win2`). Only external OTG devices can be shared; internal phone hardware is not on an external USB host hub.
