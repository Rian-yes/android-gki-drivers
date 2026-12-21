# Android GKI Out-of-Tree Kernel Drivers

Hardware-verified out-of-tree Linux kernel modules (`.ko`), GitHub Actions CI build pipelines, Magisk packaging, and userspace tooling for **rooted Android GKI devices** (developed and verified on **Samsung Galaxy A35 5G `SM-A356E`**, Exynos 1380 `s5e8835`, `5.15.153-android13-3-28444519`).

> Only working, hardware-verified driver stacks are included in `main`. Experimental/failed attempts (such as `mx140`) are intentionally excluded.

---

## Reference Device Profile & How Modules Were Compiled

All modules in this repository were built and verified on the following device. The full probe output is saved in [`device-profile.txt`](device-profile.txt).

| Parameter | Observed Value |
| :--- | :--- |
| **Device Model** | **Samsung Galaxy A35 5G (`SM-A356E`, codename `a35x`)** |
| **SoC / Platform** | Samsung Exynos 1380 (`s5e8835` / `erd8835`, `aarch64`) |
| **OS / Build ID** | Android 14 (`UP1A.231005.007.A356EXXS4AYB2`), SELinux `Enforcing` |
| **Kernel Release** | `5.15.153-android13-3-28444519` (`#1 SMP PREEMPT Mon Feb 3 18:37:26 KST 2025`) |
| **Kernel Config Flags** | `CONFIG_MODULES=y`, `CONFIG_MODVERSIONS=y`, `CONFIG_DEBUG_INFO_BTF=y`, `LTO_THIN=y` (`LTO_FULL=n`), `MODULE_SIG_FORCE=n` |

### Exact Compilation Parameters Used for `SM-A356E`
Because Samsung ships `5.15.153-android13-3-28444519` without a git commit hash in `uname -r` and with `CONFIG_MODVERSIONS=y` + `LTO_THIN=y` + `CONFIG_DEBUG_INFO_BTF=y`:
1. **ACK Branch & Commit:** `android13-5.15` at commit **`e787d6ac4af04c06a0120ad773820d43f9b851a9`** (`e787d6ac4af0`) from `android.googlesource.com/kernel/common`.
2. **Compiler & Flags:** Android Clang **`clang-r450784d`** (`ARCH=arm64`, `LLVM=1`, ThinLTO enabled, BTF enabled with `pahole`).
3. **KMI / `module_layout` CRC Matching:** Staged the reference [`Module.symvers`](drivers/usb-f-hid-fido2/f_hid_fix/Module.symvers) into `out/` before `make M=... modules` so `module_layout` and exported symbol CRCs match the running Exynos 1380 GKI kernel.
4. **Live Symbol Verification:** Verified required symbols against `/proc/kallsyms` (`__ksymtab_*`) on the phone before `insmod` (e.g. using `cdev_device_add` instead of unexported `cdev_set_parent`, and `drivers/rtl8723du-bt/scripts/check-bt-symbols.sh` for Bluetooth).
5. **On-Device Deployment:** Loaded via Magisk/KernelSU module zip or manually from `/data/vendor/fw/*.ko` with `chown root:root`, `chmod 644`, and `/system/bin/restorecon` (`u:object_r:vendor_data_file:s0`).

---

## Repository Structure & Driver Index

| Driver Stack | Directory | Kernel Modules / Binaries | CI Workflow | Documentation |
| :--- | :--- | :--- | :--- | :--- |
| **RTL8723DU USB Wi-Fi (RTW88)** | [`drivers/rtl8723du-wifi/`](drivers/rtl8723du-wifi/) | `rtw_8723du.ko`, `rtw_8723d.ko`, `rtw_8723x.ko`, `rtw_core.ko`, `rtw_usb.ko`, `mac80211.ko`, `cfg80211.ko` | [`.github/workflows/build-rtl8723du-wifi.yml`](.github/workflows/build-rtl8723du-wifi.yml) | [Wi-Fi README](drivers/rtl8723du-wifi/README.md) |
| **RTL8723DU Wi-Fi + BLE / Bluetooth (Unified)** | [`drivers/rtl8723du-bt/`](drivers/rtl8723du-bt/) | `rtw_8723du.ko`, `rtw_core.ko`, `rtw_usb.ko`, `mac80211.ko`, `btusb.ko`, `btrtl.ko`, `btintel.ko`, `bnep.ko`, `hci_vhci.ko`, `btup` | [`.github/workflows/build-rtl8723du-bt.yml`](.github/workflows/build-rtl8723du-bt.yml) | [Wi-Fi + BT README](drivers/rtl8723du-bt/README.md) |
| **Hardened USB HID Gadget + FIDO2 Key** | [`drivers/usb-f-hid-fido2/`](drivers/usb-f-hid-fido2/) | `usb_f_hid_fix.ko`, `usb_f_hid.ko`, `fido_key` (static Go daemon), KernelSU WebUI, `verify-fido-support.sh` | [`.github/workflows/build-f-hid.yml`](.github/workflows/build-f-hid.yml) | [FIDO2 Guide](docs/f_hid_hardening_and_fido2_guide.md) & [Module README](drivers/usb-f-hid-fido2/README.md) |
| **USB/IP Client (Windows → Android)** | [`drivers/usbip/`](drivers/usbip/) | `usbip-core.ko`, `vhci-hcd.ko`, `usbip` (static Go CLI), KernelSU WebUI, `usbip-share.ps1` | [`.github/workflows/build-usbip.yml`](.github/workflows/build-usbip.yml) | [USB/IP README](drivers/usbip/README.md) & [Device Probe](docs/USBIP-DEVICE-PROBE.md) |
| **Generic GKI Wi-Fi Auto-Builder** | [`drivers/rtl8723du-wifi/scripts/`](drivers/rtl8723du-wifi/scripts/) | `mt76x2u` / `mt76x0u` / `mt7601u` / `rt2800usb` / `ath9k_htc` / `rtl8xxxu` / `rtl88xxau_oot` `.ko` + `mac80211.ko`, `detect.sh` | [`.github/workflows/build-auto.yml`](.github/workflows/build-auto.yml) | [Automation Guide](drivers/rtl8723du-wifi/AUTOMATION.md) |
| **UMS9230 `mt76` Wi-Fi (Reference)** | [`drivers/rtl8723du-wifi/`](drivers/rtl8723du-wifi/) | `mt76*.ko`, `mac80211.ko`, `cfg80211.ko` | [`.github/workflows/build.yml`](.github/workflows/build.yml) | — |

---

## How to Build Your Own `.ko` Modules on Any Rooted GKI Device

Modern Android GKI kernels (`5.10+`, `5.15+`, `6.1+`) enforce strict **KMI (Kernel Module Interface) CRC checks**, **Clang/LTO matching**, and **SELinux labeling**. You do **not** need a full ROM build—just an out-of-tree module compiled against the exact kernel commit and symbol table.

### Step 1: Collect Your Device's Exact Kernel Fingerprint
Run these commands as root (`su`) on your phone (via Termux, ADB, or SSH):

```sh
uname -r
cat /proc/version
# Check LTO & module signature enforcement
zcat /proc/config.gz | grep -E "CONFIG_LTO|CONFIG_MODVERSIONS|CONFIG_MODULE_SIG|CONFIG_KALLSYMS"
# Inspect a stock vendor .ko on your device for exact vermagic & Clang version
modinfo /vendor/lib/modules/*.ko | head -n 25
```

You can also run [`drivers/rtl8723du-wifi/scripts/detect.sh`](drivers/rtl8723du-wifi/scripts/detect.sh) to generate a complete device profile automatically.

### Step 2: Match KMI Symbols & `module_layout` CRC
1. **Exact kernel commit:** Use the AOSP GKI or OEM kernel commit matching `uname -r` / `/proc/version` (for example `5.15.153-android13-3-...`).
2. **Stage `Module.symvers`:** If your device's `vmlinux` / OEM kernel has vendor hooks or KMI variations, staging a reference `Module.symvers` (see `drivers/usb-f-hid-fido2/f_hid_fix/Module.symvers` and `.github/workflows/build-f-hid.yml`) guarantees matching CRCs (`module_layout`).
3. **Verify exported symbols on the live device:** Before calling any kernel helper in your C code, check `/proc/kallsyms` on the phone:
   ```sh
   su -c 'grep __ksymtab_<symbol_name> /proc/kallsyms'
   ```
   > Example from real hardware: `cdev_set_parent` existed in headers/`Module.symvers` during compilation, but was **not** exported in the live GKI 5.15 KMI (`Unknown symbol cdev_set_parent (err -2)`). Switching to KMI-exported `cdev_device_add()` resolved `insmod` immediately.

### Step 3: Compile via GitHub Actions (No Local 30 GB Kernel Tree Needed)
Building GKI modules locally requires downloading the full kernel source, Android Clang toolchain, and running `make modules_prepare`. The workflows in `.github/workflows/` automate this in ~1 minute (once cached):
- Fork this repository and enable **GitHub Actions**.
- Trigger the workflow you need from the **Actions** tab or via GitHub CLI:
  ```sh
  gh workflow run build-f-hid.yml --ref main
  ```
- Download either the raw `.ko` artifact or the flashable **Magisk / KernelSU** zip.

> **Workflow Naming Convention:** Parametrized workflows (`workflow_dispatch` with `kbranch`, `kcommit`, `clang_ver`, `btf`, `lto` inputs such as `build-rtl8723du-bt.yml`, `build-rtl8723du-wifi.yml`, `build-f-hid.yml`, and `build-auto.yml`) must **not** include specific device model names in their workflow filenames or `name:` titles; only non-parametrized, hard-coded workflows (such as `build.yml` for `UMS9230`) should include a device/SoC name.

### How to Develop a Parametrized Module (For Any GKI Device)
To make a driver + Magisk/KernelSU module work across different GKI devices instead of hardcoding one phone, follow the 5-part pattern used by [`build-auto.yml`](.github/workflows/build-auto.yml), [`build-rtl8723du-bt.yml`](.github/workflows/build-rtl8723du-bt.yml), and [`build-f-hid.yml`](.github/workflows/build-f-hid.yml):
1. **Device Probe / Verifier Script (`scripts/detect.sh` or `scripts/verify-fido-support.sh`):** Provide a read-only root script that inspects `uname -r`, `/proc/config.gz` (`BTF`, `LTO`, `MODVERSIONS`, `MODULE_SIG_FORCE`), required `__ksymtab_*` symbols in `/proc/kallsyms`, and hardware nodes (e.g. `/sys/class/udc`, `/config/usb_gadget`), emitting a `KEY=VALUE` profile (`device-profile.txt` / `fido-device-profile.txt`).
2. **Parametrized `workflow_dispatch` Inputs:** Accept `kbranch`, `kcommit`, `clang_ver`, `btf`, and `lto` so any user can paste values from their device profile.
3. **Dynamic `Module.symvers` Resolution:** Use a pre-staged `Module.symvers` for the reference commit (fast path), and build `vmlinux` + `Module.symvers` for any other `kcommit` so `module_layout` CRCs match the target kernel.
4. **Hardware-Agnostic Userspace & Packaging:** Auto-detect device paths at runtime (e.g. `/sys/class/udc` in [`fido-daemon/gadget.go`](drivers/usb-f-hid-fido2/fido-daemon/gadget.go)), compile zero-dependency `CGO_ENABLED=0` `linux/arm64` binaries, and package `customize.sh` / `service.sh` / `action.sh` / `webroot/index.html` into a flashable `.zip`.
5. **Pre-Flight CI Checks:** Run `sh -n` on all shell scripts and unit tests (`CGO_ENABLED=0 go test ./...`) in the workflow before packaging.

### Step 4: Deploy & Load Safely on Rooted Android
For manual/persistent testing outside Magisk:
```sh
su -c '
  cp usb_f_hid_fix.ko /data/vendor/fw/usb_f_hid_fix.ko
  chown root:root /data/vendor/fw/usb_f_hid_fix.ko
  chmod 644 /data/vendor/fw/usb_f_hid_fix.ko
  /system/bin/restorecon /data/vendor/fw/usb_f_hid_fix.ko
  /system/bin/insmod /data/vendor/fw/usb_f_hid_fix.ko
'
```
If `insmod` fails, immediately check `dmesg | tail -n 30` for `Unknown symbol`, `disagrees about version of symbol`, or `avc: denied`.

---

## Building Modules Using a Coding Agent (Recommended Workflow) [Slightly risky always check what the agent changes]

Coding agents (Antigravity, Claude Code, Codex, Cursor, etc.) are remarkably effective at porting and debugging Android `.ko` modules **if you give them direct read/test access to the phone and a fast CI feedback loop**.

### Recommended Setup
1. **SSH / ADB access to the rooted phone:** Start `sshd` in Termux on the phone (e.g. port `22` or `8022`) with key-based auth and `su` (`Magisk` / `KernelSU`) enabled.
2. **GitHub CLI (`gh`) authenticated on your workstation:** Lets the agent push fixes, trigger `gh workflow run`, watch builds (`gh run watch`), and download `.ko` artifacts (`gh run download`) automatically.
3. **Clear safety boundaries:** Never let an agent blindly `rmmod` an untested module that failed registration or detach UDC inside a `kill`/`pkill` trap—read [`docs/AGENT-MODULE-BUILDING-GUIDE.md`](docs/AGENT-MODULE-BUILDING-GUIDE.md) for the exact checklist.

### Prompt Template to Kick Off a New Module Port
Copy and adapt this prompt for your coding agent:

```text
I want to build and load an out-of-tree <DRIVER_NAME> kernel module (.ko) for my rooted Android GKI device.
- Device access (termux): ssh -p 22 <user>@<phone-ip> (root via `su`) [OR] adb shell su (or a root adb daemon)
- Repo: <your-fork-url> (GitHub Actions workflow in .github/workflows/)

Please:
1. Run the repository's device probe script as root first to generate a device profile and verify compatibility before making changes:
   - Wi-Fi / general GKI: `su -c "sh drivers/rtl8723du-wifi/scripts/detect.sh"` (or `drivers/rtl8723du-bt/scripts/detect.sh`) -> produces `device-profile.txt`
   - FIDO2 / USB HID gadget: `su -c "sh drivers/usb-f-hid-fido2/scripts/verify-fido-support.sh"` -> produces `fido-device-profile.txt`
2. Use the generated profile (`ACK_BRANCH`, `COMMIT_SHORT`, `BTF`, `LTO`) and verify any additional `__ksymtab_*` symbols in `/proc/kallsyms` before editing/compiling.
3. Update the parametrized workflow/source, push, run the GitHub Actions build with the profile inputs, download the `.ko` / module zip artifact, and test `insmod` in `/data/vendor/fw/` (with `chown root:root`, `chmod 644`, `restorecon`) or flash via Magisk/KernelSU.
4. Verify with `lsmod`, `dmesg`, and device nodes, and test clean `rmmod` + reload before finishing.
```

See [`docs/AGENT-MODULE-BUILDING-GUIDE.md`](docs/AGENT-MODULE-BUILDING-GUIDE.md) for full details on crash-dump triage (`kmsg` / `ramoops`), KMI debugging, and Android USB HAL / ConfigFS pitfalls.

---

## Additional Documentation
- [`docs/AGENT-MODULE-BUILDING-GUIDE.md`](docs/AGENT-MODULE-BUILDING-GUIDE.md) — End-to-end guide for building & debugging GKI `.ko` modules with coding agents
- [`docs/f_hid_hardening_and_fido2_guide.md`](docs/f_hid_hardening_and_fido2_guide.md) — Deep dive into `usb_f_hid_fix.ko`, CVE-2026-31606, UDC/HAL watchdog safety, and FIDO2 WebAuthn emulation
- [`docs/USBIP-DEVICE-PROBE.md`](docs/USBIP-DEVICE-PROBE.md) — Live device probe, KMI symbol checks, and build notes for `usbip-core.ko` + `vhci-hcd.ko`
- [`docs/USBIP-HOST-ANALYSIS.md`](docs/USBIP-HOST-ANALYSIS.md) — KMI symbol gap analysis for `usbip-host.ko` (`usb_register_device_driver` missing on GKI 5.15)
- [`docs/SAMSUNG-EXYNOS-CAMERA-ISSUE.md`](docs/SAMSUNG-EXYNOS-CAMERA-ISSUE.md) — Notes on Samsung Exynos USB/camera quirks
- [`LICENSE`](LICENSE) — Repository license

---

## Credits & Upstream References
- **[`markatsos/android-gki-usb-wifi`](https://github.com/markatsos/android-gki-usb-wifi)** — Original upstream project that pioneered building out-of-tree Android GKI USB Wi-Fi `.ko` modules via GitHub Actions against exact ACK commits, including [`build-auto.yml`](.github/workflows/build-auto.yml), [`detect.sh`](drivers/rtl8723du-wifi/scripts/detect.sh), and the Magisk/KernelSU module packaging layout upon which this repository's Wi-Fi, Bluetooth, and FIDO2 builds are based.
- **[`lwfinger/rtw88`](https://github.com/lwfinger/rtw88)** — Out-of-tree Realtek RTW88 driver source used by the RTL8723DU Wi-Fi and unified Wi-Fi + BT workflows.
