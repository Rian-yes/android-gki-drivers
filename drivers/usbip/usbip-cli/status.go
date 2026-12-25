package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ModuleStatus tracks loaded kernel modules from /proc/modules.
type ModuleStatus struct {
	Core   bool `json:"core"`
	Client bool `json:"client"`
	Host   bool `json:"host"`
}

// NetStats holds live byte counters from /proc/net/dev.
type NetStats struct {
	Interface string `json:"iface"`
	RxBytes   uint64 `json:"rx_bytes"`
	TxBytes   uint64 `json:"tx_bytes"`
}

// ClientPortInfo enriches VHCIPort with human-readable status and speed.
type ClientPortInfo struct {
	Hub         string `json:"hub"`
	Port        int    `json:"port"`
	Status      int    `json:"status"`
	StatusLabel string `json:"status_label"`
	Speed       uint32 `json:"speed"`
	SpeedLabel  string `json:"speed_label"`
	DevID       uint32 `json:"devid"`
	LocalBusID  string `json:"local_busid"`
	Free        bool   `json:"free"`
}

// ClientStatus summarizes client mode (vhci-hcd) state.
type ClientStatus struct {
	HSUsed int              `json:"hs_used"`
	HSTotal int             `json:"hs_total"`
	SSUsed int              `json:"ss_used"`
	SSTotal int             `json:"ss_total"`
	Ports  []ClientPortInfo `json:"ports"`
}

// HostStatus summarizes host mode (usbip-host + usbipd) state.
type HostStatus struct {
	Daemon         DaemonState      `json:"daemon"`
	AutoStart      bool             `json:"auto_start"`
	UptimeSec      int64            `json:"uptime_sec"`
	ActiveTCPPeers int              `json:"active_tcp_peers"`
	Devices        []LocalUSBDevice `json:"devices"`
}

// StatusSnapshot is the complete live readings payload returned by `usbip status --json`.
type StatusSnapshot struct {
	Timestamp  int64        `json:"timestamp"`
	Kernel     string       `json:"kernel"`
	IPs        []string     `json:"ips"`
	Modules    ModuleStatus `json:"modules"`
	Net        NetStats     `json:"net"`
	Client     ClientStatus `json:"client"`
	Host       HostStatus   `json:"host"`
	SavedHost  string       `json:"saved_host"`
	DaemonLog  string       `json:"daemon_log"`
	LoadLog    string       `json:"load_log"`
}

func readModuleStatus() ModuleStatus {
	var ms ModuleStatus
	b, err := os.ReadFile("/proc/modules")
	if err != nil {
		return ms
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "usbip_core":
			ms.Core = true
		case "vhci_hcd":
			ms.Client = true
		case "usbip_host":
			ms.Host = true
		}
	}
	return ms
}

func readKernelRelease() string {
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return ""
	}
	b := make([]byte, 0, len(u.Release))
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

func listLocalIPs() []string {
	var ips []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 != nil && !v4.IsLoopback() {
				ips = append(ips, v4.String())
			}
		}
	}
	return ips
}

// ParseProcNetDev picks the primary active network interface (preferring wlan/eth/rndis) and its Rx/Tx bytes.
func ParseProcNetDev(content string) NetStats {
	var best NetStats
	var fallback NetStats
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:idx])
		if iface == "lo" || strings.HasPrefix(iface, "dummy") {
			continue
		}
		fields := strings.Fields(line[idx+1:])
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fields[0], 10, 64)
		tx, _ := strconv.ParseUint(fields[8], 10, 64)
		cur := NetStats{Interface: iface, RxBytes: rx, TxBytes: tx}
		if strings.HasPrefix(iface, "wlan") || strings.HasPrefix(iface, "eth") || strings.HasPrefix(iface, "rndis") {
			if rx+tx >= best.RxBytes+best.TxBytes {
				best = cur
			}
		} else if rx+tx >= fallback.RxBytes+fallback.TxBytes {
			fallback = cur
		}
	}
	if best.Interface != "" {
		return best
	}
	return fallback
}

func readNetStats() NetStats {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return NetStats{}
	}
	return ParseProcNetDev(string(b))
}

func countActiveTCPPort(portHex string) int {
	count := 0
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		first := true
		for sc.Scan() {
			if first {
				first = false
				continue
			}
			f := strings.Fields(sc.Text())
			if len(f) < 4 {
				continue
			}
			// state 01 = TCP_ESTABLISHED
			if f[3] != "01" {
				continue
			}
			if strings.HasSuffix(strings.ToUpper(f[1]), ":"+portHex) {
				count++
			}
		}
	}
	return count
}

func vhciStatusLabel(sta int) string {
	switch sta {
	case 4:
		return "Free"
	case 5:
		return "Connecting"
	case 6:
		return "Connected"
	case 7:
		return "Error"
	default:
		return "Active"
	}
}

func readLogTail(path string, maxLines int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

// BuildStatusSnapshot gathers live readings across modules, client ports, host devices, network, and logs.
func BuildStatusSnapshot() StatusSnapshot {
	now := time.Now().Unix()
	mods := readModuleStatus()

	var cs ClientStatus
	if mods.Client {
		if ports, err := ReadVHCIStatus(); err == nil {
			for _, p := range ports {
				if p.Hub == "hs" {
					cs.HSTotal++
					if !p.IsFree() {
						cs.HSUsed++
					}
				} else if p.Hub == "ss" {
					cs.SSTotal++
					if !p.IsFree() {
						cs.SSUsed++
					}
				}
				cs.Ports = append(cs.Ports, ClientPortInfo{
					Hub:         p.Hub,
					Port:        p.Port,
					Status:      p.Status,
					StatusLabel: vhciStatusLabel(p.Status),
					Speed:       p.Speed,
					SpeedLabel:  SpeedName(p.Speed),
					DevID:       p.DevID,
					LocalBusID:  p.LocalBusID,
					Free:        p.IsFree(),
				})
			}
		}
	}

	ds := ReadDaemonState(defaultDaemonPID, defaultDaemonState)
	var uptime int64
	if ds.Running && ds.StartedAt > 0 && now >= ds.StartedAt {
		uptime = now - ds.StartedAt
	}
	devs, _ := ListLocalUSBDevices()
	autoStart := readSysfsTrim("/data/local/tmp/usbip_autostart_host") == "1"

	return StatusSnapshot{
		Timestamp: now,
		Kernel:    readKernelRelease(),
		IPs:       listLocalIPs(),
		Modules:   mods,
		Net:       readNetStats(),
		Client:    cs,
		Host: HostStatus{
			Daemon:         ds,
			AutoStart:      autoStart,
			UptimeSec:      uptime,
			ActiveTCPPeers: countActiveTCPPort("0CA8"), // 3240 decimal
			Devices:        devs,
		},
		SavedHost: readSysfsTrim("/data/local/tmp/usbip_host.conf"),
		DaemonLog: readLogTail(defaultDaemonLog, 60),
		LoadLog:   readLogTail("/data/local/tmp/usbip_load.log", 40),
	}
}

func printStatusJSON() error {
	snap := BuildStatusSnapshot()
	if snap.Host.Devices == nil {
		snap.Host.Devices = []LocalUSBDevice{}
	}
	if snap.Client.Ports == nil {
		snap.Client.Ports = []ClientPortInfo{}
	}
	if snap.IPs == nil {
		snap.IPs = []string{}
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(b, '\n'))
	return err
}

// Unused path guard kept clean for future extensions.
var _ = filepath.Join
