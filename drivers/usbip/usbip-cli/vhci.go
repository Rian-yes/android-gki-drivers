package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	vhciSysfsDir = "/sys/devices/platform/vhci_hcd.0"
	vdevStNull   = 4 // VDEV_ST_NULL in Linux vhci_hcd
)

// VHCIPort represents one row from /sys/devices/platform/vhci_hcd.0/status.
type VHCIPort struct {
	Hub        string
	Port       int
	Status     int
	Speed      uint32
	DevID      uint32
	SockFD     int
	LocalBusID string
}

// IsFree reports whether the virtual port is currently unused.
func (p VHCIPort) IsFree() bool {
	return p.Status == vdevStNull
}

// ParseVHCIStatus parses the text content of vhci_hcd.0/status.
func ParseVHCIStatus(content string) ([]VHCIPort, error) {
	var ports []VHCIPort
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "hub ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		portNum, err := strconv.Atoi(fields[1])
		if err != nil {
			return nil, fmt.Errorf("parse port %q: %w", fields[1], err)
		}
		sta, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("parse status %q: %w", fields[2], err)
		}
		spd, err := strconv.ParseUint(fields[3], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse speed %q: %w", fields[3], err)
		}
		devid, err := strconv.ParseUint(fields[4], 16, 32)
		if err != nil {
			return nil, fmt.Errorf("parse devid %q: %w", fields[4], err)
		}
		sockfd, err := strconv.Atoi(fields[5])
		if err != nil {
			return nil, fmt.Errorf("parse sockfd %q: %w", fields[5], err)
		}
		ports = append(ports, VHCIPort{
			Hub:        fields[0],
			Port:       portNum,
			Status:     sta,
			Speed:      uint32(spd),
			DevID:      uint32(devid),
			SockFD:     sockfd,
			LocalBusID: fields[6],
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return ports, nil
}

// ReadVHCIStatus reads and parses /sys/devices/platform/vhci_hcd.0/status.
func ReadVHCIStatus() ([]VHCIPort, error) {
	data, err := os.ReadFile(filepath.Join(vhciSysfsDir, "status"))
	if err != nil {
		return nil, fmt.Errorf("read vhci status (is vhci-hcd.ko loaded?): %w", err)
	}
	return ParseVHCIStatus(string(data))
}

// SelectFreePort picks a free hs or ss virtual port matching the device speed.
func SelectFreePort(ports []VHCIPort, speed uint32) (int, error) {
	wantHub := "hs"
	if speed >= usbSpeedSuper {
		wantHub = "ss"
	}
	for _, p := range ports {
		if p.Hub == wantHub && p.IsFree() {
			return p.Port, nil
		}
	}
	return -1, fmt.Errorf("no free %s vhci port available", wantHub)
}

// AttachVHCI hands the imported socket fd and device metadata to vhci_hcd.
func AttachVHCI(port int, sockfd uintptr, devid uint32, speed uint32) error {
	payload := fmt.Sprintf("%d %d %d %d\n", port, sockfd, devid, speed)
	return os.WriteFile(filepath.Join(vhciSysfsDir, "attach"), []byte(payload), 0200)
}

// DetachVHCI detaches the device on the given virtual port.
func DetachVHCI(port int) error {
	payload := fmt.Sprintf("%d\n", port)
	return os.WriteFile(filepath.Join(vhciSysfsDir, "detach"), []byte(payload), 0200)
}
