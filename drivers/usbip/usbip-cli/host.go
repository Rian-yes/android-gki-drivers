package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	usbSysfsDevices  = "/sys/bus/usb/devices"
	usbSysfsDrivers  = "/sys/bus/usb/drivers"
	usbipHostDrvDir  = "/sys/bus/usb/drivers/usbip-host"
	exportedConfPath = "/data/local/tmp/usbip_exported.conf"

	sdevStAvailable = 1
	sdevStUsed      = 2
	sdevStError     = 3
)

// LocalInterface describes one interface of a locally attached USB device.
type LocalInterface struct {
	BusID    string `json:"busid"`
	Class    uint8  `json:"class"`
	SubClass uint8  `json:"subclass"`
	Protocol uint8  `json:"protocol"`
	Driver   string `json:"driver"`
}

// LocalUSBDevice describes an external USB device plugged into Android (OTG).
type LocalUSBDevice struct {
	USBDevice
	Manufacturer string           `json:"manufacturer"`
	Product      string           `json:"product"`
	Serial       string           `json:"serial"`
	SpeedLabel   string           `json:"speed_label"`
	ClassLabel   string           `json:"class_label"`
	State        string           `json:"state"` // local | shared | used | error | partial
	UsbipStatus  int              `json:"usbip_status"`
	PrimaryIntf  string           `json:"primary_intf"`
	Exported     bool             `json:"exported"`
	Intfs        []LocalInterface `json:"intfs"`
}

func readSysfsTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func parseSysfsHex(path string) uint64 {
	s := strings.TrimPrefix(strings.ToLower(readSysfsTrim(path)), "0x")
	if s == "" {
		return 0
	}
	v, _ := strconv.ParseUint(s, 16, 64)
	return v
}

func parseSysfsDec(path string) uint64 {
	s := readSysfsTrim(path)
	if s == "" {
		return 0
	}
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

// SpeedStringToCode converts sysfs speed text (e.g. "480", "5000") to USB/IP wire speed code.
func SpeedStringToCode(s string) uint32 {
	switch strings.TrimSpace(s) {
	case "1.5":
		return 1 // low
	case "12":
		return 2 // full
	case "480":
		return 3 // high
	case "5000":
		return 5 // super
	case "10000", "20000":
		return 6 // super+
	default:
		return 0
	}
}

// FriendlyClassName returns a plain-language label for a USB class or composite interface list.
func FriendlyClassName(devClass uint8, intfs []LocalInterface) string {
	code := devClass
	if (code == 0 || code == 0xef) && len(intfs) > 0 {
		// Pick the most meaningful non-zero interface class
		for _, in := range intfs {
			if in.Class == 0x08 {
				return "Storage Drive"
			}
		}
		for _, in := range intfs {
			if in.Class == 0x03 {
				return "HID (Input)"
			}
		}
		for _, in := range intfs {
			if in.Class == 0x01 {
				return "Audio Device"
			}
		}
		for _, in := range intfs {
			if in.Class == 0x0e {
				return "Camera / Video"
			}
		}
		for _, in := range intfs {
			if in.Class == 0xe0 {
				return "Wireless / BT"
			}
		}
		for _, in := range intfs {
			if in.Class == 0x02 || in.Class == 0x0a {
				return "Serial / Network"
			}
		}
		code = intfs[0].Class
	}
	switch code {
	case 0x01:
		return "Audio Device"
	case 0x02:
		return "Network / CDC"
	case 0x03:
		return "HID (Input)"
	case 0x06:
		return "Scanner / Camera"
	case 0x07:
		return "Printer"
	case 0x08:
		return "Storage Drive"
	case 0x09:
		return "USB Hub"
	case 0x0a:
		return "CDC Data"
	case 0x0b:
		return "Smart Card"
	case 0x0e:
		return "Camera / Video"
	case 0xe0:
		return "Wireless / BT"
	case 0xfe:
		return "App Specific"
	case 0xff:
		return "Vendor Specific"
	default:
		return "USB Device"
	}
}

func readDriverName(devPath string) string {
	target, err := os.Readlink(filepath.Join(devPath, "driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// isVHCIDevice reports whether sysfs device path sits under vhci_hcd (attached client device).
func isVHCIDevice(devPath string) bool {
	realPath, err := filepath.EvalSymlinks(devPath)
	if err != nil {
		return strings.Contains(devPath, "vhci_hcd")
	}
	return strings.Contains(realPath, "vhci_hcd")
}

func loadExportedSet() map[string]bool {
	out := make(map[string]bool)
	b, err := os.ReadFile(exportedConfPath)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(line)
		if s != "" {
			out[s] = true
		}
	}
	return out
}

func saveExportedSet(set map[string]bool) error {
	keys := make([]string, 0, len(set))
	for k, v := range set {
		if v && k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	data := ""
	if len(keys) > 0 {
		data = strings.Join(keys, "\n") + "\n"
	}
	return os.WriteFile(exportedConfPath, []byte(data), 0644)
}

func validBusID(busid string) bool {
	if len(busid) == 0 || len(busid) >= 32 {
		return false
	}
	if strings.ContainsAny(busid, "/\\\n\r\t ") || strings.Contains(busid, "..") {
		return false
	}
	return true
}

// ListLocalUSBDevices discovers external USB devices plugged into Android (excluding hubs and vhci_hcd).
func ListLocalUSBDevices() ([]LocalUSBDevice, error) {
	entries, err := os.ReadDir(usbSysfsDevices)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", usbSysfsDevices, err)
	}
	exported := loadExportedSet()
	var devs []LocalUSBDevice

	for _, e := range entries {
		name := e.Name()
		// Skip interfaces (contain ':') and root hubs ("usb1", "usb2", ...)
		if strings.Contains(name, ":") || strings.HasPrefix(name, "usb") {
			continue
		}
		devPath := filepath.Join(usbSysfsDevices, name)
		idVendor := readSysfsTrim(filepath.Join(devPath, "idVendor"))
		if idVendor == "" {
			continue
		}
		if isVHCIDevice(devPath) {
			continue
		}
		devClass := uint8(parseSysfsHex(filepath.Join(devPath, "bDeviceClass")))
		if devClass == 0x09 { // skip USB hubs
			continue
		}

		realPath, err := filepath.EvalSymlinks(devPath)
		if err != nil {
			realPath = devPath
		}

		speedCode := SpeedStringToCode(readSysfsTrim(filepath.Join(devPath, "speed")))
		cfgVal := uint8(parseSysfsDec(filepath.Join(devPath, "bConfigurationValue")))
		numIntfs := uint8(parseSysfsDec(filepath.Join(devPath, "bNumInterfaces")))

		var intfs []LocalInterface
		var wireIntfs []USBInterface
		prefix := name + ":"
		for _, ie := range entries {
			iname := ie.Name()
			if !strings.HasPrefix(iname, prefix) {
				continue
			}
			// Only inspect active configuration interfaces when cfgVal is known
			if cfgVal > 0 && !strings.HasPrefix(iname, fmt.Sprintf("%s:%d.", name, cfgVal)) {
				continue
			}
			ip := filepath.Join(usbSysfsDevices, iname)
			ic := uint8(parseSysfsHex(filepath.Join(ip, "bInterfaceClass")))
			isc := uint8(parseSysfsHex(filepath.Join(ip, "bInterfaceSubClass")))
			ipr := uint8(parseSysfsHex(filepath.Join(ip, "bInterfaceProtocol")))
			drv := readDriverName(ip)
			intfs = append(intfs, LocalInterface{
				BusID:    iname,
				Class:    ic,
				SubClass: isc,
				Protocol: ipr,
				Driver:   drv,
			})
			wireIntfs = append(wireIntfs, USBInterface{
				Class:    ic,
				SubClass: isc,
				Protocol: ipr,
			})
		}
		sort.Slice(intfs, func(i, j int) bool { return intfs[i].BusID < intfs[j].BusID })
		if numIntfs == 0 && len(intfs) > 0 {
			numIntfs = uint8(len(intfs))
		}

		primary := ""
		usbipStatus := 0
		boundHost := 0
		for _, in := range intfs {
			if in.Driver == "usbip-host" {
				boundHost++
				stPath := filepath.Join(usbSysfsDevices, in.BusID, "usbip_status")
				if st := readSysfsTrim(stPath); st != "" {
					primary = in.BusID
					usbipStatus, _ = strconv.Atoi(st)
				}
			}
		}

		state := "local"
		if primary != "" {
			switch usbipStatus {
			case sdevStAvailable:
				state = "shared"
			case sdevStUsed:
				state = "used"
			case sdevStError:
				state = "error"
			default:
				state = "shared"
			}
		} else if boundHost > 0 {
			state = "partial"
		}

		d := LocalUSBDevice{
			USBDevice: USBDevice{
				Path:              realPath,
				BusID:             name,
				BusNum:            uint32(parseSysfsDec(filepath.Join(devPath, "busnum"))),
				DevNum:            uint32(parseSysfsDec(filepath.Join(devPath, "devnum"))),
				Speed:             speedCode,
				IDVendor:          uint16(parseSysfsHex(filepath.Join(devPath, "idVendor"))),
				IDProduct:         uint16(parseSysfsHex(filepath.Join(devPath, "idProduct"))),
				BCDDevice:         uint16(parseSysfsHex(filepath.Join(devPath, "bcdDevice"))),
				BDeviceClass:      devClass,
				BDeviceSubClass:   uint8(parseSysfsHex(filepath.Join(devPath, "bDeviceSubClass"))),
				BDeviceProtocol:   uint8(parseSysfsHex(filepath.Join(devPath, "bDeviceProtocol"))),
				BConfigurationVal: cfgVal,
				BNumConfigs:       uint8(parseSysfsDec(filepath.Join(devPath, "bNumConfigurations"))),
				BNumInterfaces:    numIntfs,
				Interfaces:        wireIntfs,
			},
			Manufacturer: readSysfsTrim(filepath.Join(devPath, "manufacturer")),
			Product:      readSysfsTrim(filepath.Join(devPath, "product")),
			Serial:       readSysfsTrim(filepath.Join(devPath, "serial")),
			SpeedLabel:   SpeedName(speedCode),
			ClassLabel:   FriendlyClassName(devClass, intfs),
			State:        state,
			UsbipStatus:  usbipStatus,
			PrimaryIntf:  primary,
			Exported:     exported[name] || primary != "",
			Intfs:        intfs,
		}
		devs = append(devs, d)
	}

	sort.Slice(devs, func(i, j int) bool { return devs[i].BusID < devs[j].BusID })
	return devs, nil
}

func findLocalDevice(busid string) (*LocalUSBDevice, error) {
	devs, err := ListLocalUSBDevices()
	if err != nil {
		return nil, err
	}
	for i := range devs {
		if devs[i].BusID == busid {
			return &devs[i], nil
		}
	}
	return nil, fmt.Errorf("USB device %q not found (is it plugged into OTG?)", busid)
}

// ShareDevice binds all interfaces of busid to usbip-host so remote PCs can attach it.
func ShareDevice(busid string) error {
	if !validBusID(busid) {
		return fmt.Errorf("invalid busid %q", busid)
	}
	if _, err := os.Stat(usbipHostDrvDir); err != nil {
		return fmt.Errorf("usbip-host.ko is not loaded (%s missing)", usbipHostDrvDir)
	}
	dev, err := findLocalDevice(busid)
	if err != nil {
		return err
	}
	if len(dev.Intfs) == 0 {
		return fmt.Errorf("device %s has no active USB interfaces", busid)
	}
	if dev.State == "shared" || dev.State == "used" {
		return nil
	}

	// 1. Add busid to match_busid
	if err := os.WriteFile(filepath.Join(usbipHostDrvDir, "match_busid"), []byte("add "+busid+"\n"), 0200); err != nil {
		return fmt.Errorf("add match_busid: %w", err)
	}

	// 2. Unbind any existing Android class drivers from all interfaces
	for _, in := range dev.Intfs {
		if in.Driver != "" && in.Driver != "usbip-host" {
			unbindPath := filepath.Join(usbSysfsDrivers, in.Driver, "unbind")
			if err := os.WriteFile(unbindPath, []byte(in.BusID+"\n"), 0200); err != nil {
				return fmt.Errorf("unbind %s from %s: %w", in.BusID, in.Driver, err)
			}
		}
	}

	// 3. Bind primary interface; GKI usbip-host claims all sibling interfaces automatically.
	primary := dev.Intfs[0].BusID
	if err := os.WriteFile(filepath.Join(usbipHostDrvDir, "bind"), []byte(primary+"\n"), 0200); err != nil {
		return fmt.Errorf("bind %s to usbip-host: %w", primary, err)
	}

	// 4. Record in exported list
	set := loadExportedSet()
	set[busid] = true
	_ = saveExportedSet(set)

	// 5. Verify sysfs node appeared
	stPath := filepath.Join(usbSysfsDevices, primary, "usbip_status")
	if _, err := os.Stat(stPath); err != nil {
		return fmt.Errorf("bound %s but %s did not appear", primary, stPath)
	}
	return nil
}

// UnshareDevice disconnects any active client, unbinds usbip-host, and rebinds stock Android drivers.
func UnshareDevice(busid string) error {
	if !validBusID(busid) {
		return fmt.Errorf("invalid busid %q", busid)
	}
	dev, err := findLocalDevice(busid)
	if err != nil {
		// Still remove stale entry from exported list
		set := loadExportedSet()
		delete(set, busid)
		_ = saveExportedSet(set)
		return err
	}

	// 1. If a remote PC is connected, ask stub_dev to tear down the socket first
	if dev.PrimaryIntf != "" && dev.UsbipStatus == sdevStUsed {
		sockfdPath := filepath.Join(usbSysfsDevices, dev.PrimaryIntf, "usbip_sockfd")
		_ = os.WriteFile(sockfdPath, []byte("-1\n"), 0200)
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			st, _ := strconv.Atoi(readSysfsTrim(filepath.Join(usbSysfsDevices, dev.PrimaryIntf, "usbip_status")))
			if st != sdevStUsed {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// 2. Unbind primary interface from usbip-host (releases all claimed siblings)
	if _, err := os.Stat(usbipHostDrvDir); err == nil {
		if dev.PrimaryIntf != "" {
			_ = os.WriteFile(filepath.Join(usbipHostDrvDir, "unbind"), []byte(dev.PrimaryIntf+"\n"), 0200)
		} else {
			for _, in := range dev.Intfs {
				if in.Driver == "usbip-host" {
					_ = os.WriteFile(filepath.Join(usbipHostDrvDir, "unbind"), []byte(in.BusID+"\n"), 0200)
					break
				}
			}
		}
		// 3. Rebind interfaces back to stock Android drivers and clear match_busid
		_ = os.WriteFile(filepath.Join(usbipHostDrvDir, "rebind"), []byte(busid+"\n"), 0200)
	}

	set := loadExportedSet()
	delete(set, busid)
	_ = saveExportedSet(set)
	return nil
}

// UnshareAllDevices unshares every device currently bound to usbip-host.
func UnshareAllDevices() error {
	devs, err := ListLocalUSBDevices()
	if err != nil {
		return err
	}
	var lastErr error
	for _, d := range devs {
		if d.State != "local" || d.Exported {
			if err := UnshareDevice(d.BusID); err != nil {
				lastErr = err
			}
		}
	}
	_ = saveExportedSet(map[string]bool{})
	return lastErr
}
