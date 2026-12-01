package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	gadgetDir = "/config/usb_gadget/g1"
	funcDir   = gadgetDir + "/functions/hid_fix.0"
	cfgDir    = gadgetDir + "/configs/b.1"
	linkPath  = cfgDir + "/f_hid"
)

var fidoReportDesc = []byte{
	0x06, 0xD0, 0xF1, // Usage Page (FIDO: 0xF1D0)
	0x09, 0x01,       // Usage (CTAPHID: 0x01)
	0xA1, 0x01,       // Collection (Application)
	0x09, 0x20,       //   Usage (Data In)
	0x15, 0x00,       //   Logical Minimum (0)
	0x26, 0xFF, 0x00, //   Logical Maximum (255)
	0x75, 0x08,       //   Report Size (8)
	0x95, 0x40,       //   Report Count (64)
	0x81, 0x02,       //   Input (Data, Var, Abs)
	0x09, 0x21,       //   Usage (Data Out)
	0x15, 0x00,       //   Logical Minimum (0)
	0x26, 0xFF, 0x00, //   Logical Maximum (255)
	0x75, 0x08,       //   Report Size (8)
	0x95, 0x40,       //   Report Count (64)
	0x91, 0x02,       //   Output (Data, Var, Abs)
	0xC0,             // End Collection
}

func detectUDC() string {
	entries, err := os.ReadDir("/sys/class/udc")
	if err != nil {
		return "13200000.dwc3"
	}
	for _, e := range entries {
		if e.Name() != "" {
			return e.Name()
		}
	}
	return "13200000.dwc3"
}

func readUDCState(udc string) string {
	b, err := os.ReadFile(filepath.Join("/sys/class/udc", udc, "state"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func ensureModuleLoaded() {
	b, err := os.ReadFile("/proc/modules")
	if err == nil {
		s := string(b)
		if strings.Contains(s, "usb_f_hid") {
			return
		}
	}
	candidates := []string{
		"/data/vendor/fw/usb_f_hid_fix.ko",
		"/data/vendor/firmware/usb_f_hid_fix.ko",
		"/data/local/tmp/usb_f_hid_fix.ko",
	}
	if matches, _ := filepath.Glob("/data/adb/modules/*/modules/usb_f_hid_fix.ko"); len(matches) > 0 {
		candidates = append(matches, candidates...)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			log.Printf("[*] Loading kernel module %s...", p)
			_ = exec.Command("insmod", p).Run()
			return
		}
	}
}

func getprop(key string) string {
	out, err := exec.Command("/system/bin/getprop", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func setprop(key, val string) {
	_ = exec.Command("/system/bin/setprop", key, val).Run()
}

func waitUSBState(target string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if getprop("sys.usb.state") == target {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return getprop("sys.usb.state") == target
}

func ensureHidFuncDir() error {
	if _, err := os.Stat(funcDir); err == nil {
		return nil
	}
	if err := os.MkdirAll(funcDir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(funcDir, "report_desc"), fidoReportDesc, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(funcDir, "report_length"), []byte("64\n"), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(funcDir, "subclass"), []byte("0\n"), 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(funcDir, "protocol"), []byte("0\n"), 0644)
}

func isGadgetBound(composite bool) bool {
	if _, err := os.Lstat(linkPath); err != nil {
		return false
	}
	devs, _ := filepath.Glob("/dev/hidg*")
	if len(devs) == 0 {
		return false
	}
	if !composite {
		entries, _ := filepath.Glob(cfgDir + "/f*")
		for _, e := range entries {
			if filepath.Base(e) != "f_hid" {
				return false
			}
		}
	}
	return true
}

func waitUSBSettled(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cfg := getprop("sys.usb.config")
		st := getprop("sys.usb.state")
		if cfg == "" || cfg == st {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readCurrentUDC() string {
	b, err := os.ReadFile(gadgetDir + "/UDC")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func isTetheringActive() bool {
	cfg := getprop("sys.usb.config")
	return strings.Contains(cfg, "rndis") || strings.Contains(cfg, "ncm")
}

func unlinkHidPreserveOthers() {
	if _, err := os.Lstat(linkPath); err != nil {
		return
	}
	waitUSBSettled(2 * time.Second)
	prevUDC := readCurrentUDC()
	log.Printf("[*] USB tethering active — yielding f_hid so RNDIS/NCM works cleanly")
	if prevUDC != "" {
		_ = os.WriteFile(gadgetDir+"/UDC", []byte("\n"), 0644)
	}
	_ = os.Remove(linkPath)
	if prevUDC != "" {
		_ = os.WriteFile(gadgetDir+"/UDC", []byte(prevUDC+"\n"), 0644)
	}
}

func setupUSBGadget(composite bool, forceRebind bool) (string, error) {
	ensureModuleLoaded()
	if _, err := os.Stat(gadgetDir); err != nil {
		return "", fmt.Errorf("gadget dir %s missing: %w", gadgetDir, err)
	}
	if composite && isTetheringActive() {
		unlinkHidPreserveOthers()
		return "", fmt.Errorf("usb tethering (rndis/ncm) active; f_hid yielded")
	}
	if !forceRebind && isGadgetBound(composite) {
		devs, _ := filepath.Glob("/dev/hidg*")
		if len(devs) > 0 {
			_ = os.Chmod(devs[0], 0666)
			return devs[0], nil
		}
	}

	udc := detectUDC()
	if err := ensureHidFuncDir(); err != nil {
		return "", fmt.Errorf("create hid_fix.0: %w", err)
	}

	if composite {
		// Wait for Android init/USB HAL to finish any active sys.usb.config transition.
		waitUSBSettled(2 * time.Second)
		prevUDC := readCurrentUDC()
		targetUDC := prevUDC
		if targetUDC == "" {
			targetUDC = udc
		}

		log.Printf("[*] Binding FIDO2 HID in composite mode alongside existing USB functions...")
		// Guarantee UDC is always restored if it was bound, preventing Samsung USB HAL watchdog reboots.
		udcCleared := false
		defer func() {
			if udcCleared && readCurrentUDC() == "" {
				_ = os.WriteFile(gadgetDir+"/UDC", []byte(targetUDC+"\n"), 0644)
			}
		}()

		if prevUDC != "" {
			_ = os.WriteFile(gadgetDir+"/UDC", []byte("\n"), 0644)
			udcCleared = true
		}
		if _, err := os.Lstat(linkPath); err != nil {
			if err := os.Symlink(funcDir, linkPath); err != nil {
				return "", fmt.Errorf("symlink f_hid: %w", err)
			}
		}
		if err := os.WriteFile(gadgetDir+"/UDC", []byte(targetUDC+"\n"), 0644); err != nil {
			return "", fmt.Errorf("bind UDC %s: %w", targetUDC, err)
		}
		udcCleared = false
	} else {
		// Exclusive mode: disable Android init USB control and bind only f_hid.
		log.Printf("[*] Switching USB gadget to dedicated FIDO2 HID mode...")
		setprop("sys.usb.ffs.ready", "0")
		setprop("sys.usb.config", "none")
		waitUSBState("none", 5*time.Second)
		time.Sleep(300 * time.Millisecond)

		_ = os.WriteFile(gadgetDir+"/UDC", []byte("\n"), 0644)
		entries, _ := filepath.Glob(cfgDir + "/f*")
		for _, e := range entries {
			_ = os.Remove(e)
		}
		if err := os.Symlink(funcDir, linkPath); err != nil {
			return "", fmt.Errorf("symlink f_hid: %w", err)
		}
		if err := os.WriteFile(gadgetDir+"/UDC", []byte(udc+"\n"), 0644); err != nil {
			return "", fmt.Errorf("bind UDC %s: %w", udc, err)
		}
	}

	time.Sleep(300 * time.Millisecond)
	devs, _ := filepath.Glob("/dev/hidg*")
	if len(devs) == 0 {
		return "", fmt.Errorf("/dev/hidg* did not appear after binding %s", udc)
	}
	for _, d := range devs {
		_ = os.Chmod(d, 0666)
	}
	log.Printf("[✓] USB HID Gadget bound to %s -> %s", udc, devs[0])
	return devs[0], nil
}

func teardownUSBGadget() {
	if _, err := os.Lstat(linkPath); err == nil {
		_ = os.WriteFile(gadgetDir+"/UDC", []byte("\n"), 0644)
		_ = os.Remove(linkPath)
	}
	setprop("sys.usb.config", "mtp,adb")
	setprop("sys.usb.ffs.ready", "1")
	log.Printf("[✓] USB HID Gadget unlinked; restored mtp,adb")
}
