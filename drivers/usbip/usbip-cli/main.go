package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usbip - static USB/IP client & host manager for Android GKI

Client Mode (Windows/Linux PC -> Android):
  usbip list -r <host[:port]>
  usbip attach -r <host[:port]> -b <busid>
  usbip detach -p <port>
  usbip port

Host Mode (Android OTG -> Windows/Linux PC):
  usbip host list
  usbip host share -b <busid>
  usbip host unshare -b <busid>
  usbip host unshare-all
  usbip daemon [--listen 0.0.0.0:3240] [--pid /data/local/tmp/usbipd.pid] [--log /data/local/tmp/usbipd.log]

Live Readings:
  usbip status [--json]
`)
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}

	subcmd := os.Args[1]
	switch subcmd {
	case "list":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		remote := fs.String("r", "", "remote USB/IP host[:port]")
		_ = fs.Parse(os.Args[2:])
		if *remote == "" {
			usage()
		}
		devs, err := ListRemoteDevices(*remote)
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip list: %v\n", err)
			os.Exit(1)
		}
		if len(devs) == 0 {
			fmt.Println("No exportable USB devices found.")
			return
		}
		fmt.Printf("Exportable USB devices (%s):\n", *remote)
		for _, d := range devs {
			fmt.Printf(" - busid %s (%04x:%04x) - %s\n", d.BusID, d.IDVendor, d.IDProduct, SpeedName(d.Speed))
		}

	case "attach":
		fs := flag.NewFlagSet("attach", flag.ExitOnError)
		remote := fs.String("r", "", "remote USB/IP host[:port]")
		busid := fs.String("b", "", "remote busid (e.g. 1-2)")
		_ = fs.Parse(os.Args[2:])
		if *remote == "" || *busid == "" {
			usage()
		}

		ports, err := ReadVHCIStatus()
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip attach: %v\n", err)
			os.Exit(1)
		}

		conn, dev, err := ImportRemoteDevice(*remote, *busid)
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip attach: %v\n", err)
			os.Exit(1)
		}
		defer conn.Close()

		port, err := SelectFreePort(ports, dev.Speed)
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip attach: %v\n", err)
			os.Exit(1)
		}

		sockFile, err := conn.File()
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip attach: dup socket fd: %v\n", err)
			os.Exit(1)
		}
		defer sockFile.Close()

		if err := AttachVHCI(port, sockFile.Fd(), dev.DevID(), dev.Speed); err != nil {
			fmt.Fprintf(os.Stderr, "usbip attach: write sysfs attach: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Attached %s (%04x:%04x, %s) to vhci port %d\n",
			dev.BusID, dev.IDVendor, dev.IDProduct, SpeedName(dev.Speed), port)

	case "detach":
		fs := flag.NewFlagSet("detach", flag.ExitOnError)
		portStr := fs.String("p", "", "vhci port number")
		_ = fs.Parse(os.Args[2:])
		if *portStr == "" {
			usage()
		}
		port, err := strconv.Atoi(*portStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip detach: invalid port %q\n", *portStr)
			os.Exit(1)
		}
		if err := DetachVHCI(port); err != nil {
			fmt.Fprintf(os.Stderr, "usbip detach: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Detached vhci port %d\n", port)

	case "port":
		ports, err := ReadVHCIStatus()
		if err != nil {
			fmt.Fprintf(os.Stderr, "usbip port: %v\n", err)
			os.Exit(1)
		}
		active := 0
		for _, p := range ports {
			if !p.IsFree() {
				active++
				fmt.Printf("Port %02d (%s): status=%d speed=%s devid=%08x local_busid=%s\n",
					p.Port, p.Hub, p.Status, SpeedName(p.Speed), p.DevID, p.LocalBusID)
			}
		}
		if active == 0 {
			fmt.Printf("No active USB/IP devices (%d vhci ports free).\n", len(ports))
		}

	case "host":
		if len(os.Args) < 3 {
			usage()
		}
		switch os.Args[2] {
		case "list":
			devs, err := ListLocalUSBDevices()
			if err != nil {
				fmt.Fprintf(os.Stderr, "usbip host list: %v\n", err)
				os.Exit(1)
			}
			if len(devs) == 0 {
				fmt.Println("No external USB OTG devices found.")
				return
			}
			for _, d := range devs {
				name := d.Product
				if name == "" {
					name = d.ClassLabel
				}
				fmt.Printf(" - %s (%04x:%04x) %s [%s] state=%s\n",
					d.BusID, d.IDVendor, d.IDProduct, name, d.SpeedLabel, d.State)
			}

		case "share":
			fs := flag.NewFlagSet("host share", flag.ExitOnError)
			busid := fs.String("b", "", "local OTG busid (e.g. 1-1)")
			_ = fs.Parse(os.Args[3:])
			if *busid == "" {
				usage()
			}
			if err := ShareDevice(*busid); err != nil {
				fmt.Fprintf(os.Stderr, "usbip host share: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("Shared %s via usbip-host.\n", *busid)

		case "unshare":
			fs := flag.NewFlagSet("host unshare", flag.ExitOnError)
			busid := fs.String("b", "", "local OTG busid (e.g. 1-1)")
			_ = fs.Parse(os.Args[3:])
			if *busid == "" {
				usage()
			}
			if err := UnshareDevice(*busid); err != nil {
				fmt.Fprintf(os.Stderr, "usbip host unshare: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("Unshared %s and restored Android driver.\n", *busid)

		case "unshare-all":
			if err := UnshareAllDevices(); err != nil {
				fmt.Fprintf(os.Stderr, "usbip host unshare-all: %v\n", err)
				os.Exit(1)
			}
			fmt.Println("Unshared all USB/IP host devices.")

		default:
			usage()
		}

	case "daemon":
		fs := flag.NewFlagSet("daemon", flag.ExitOnError)
		listen := fs.String("listen", defaultDaemonAddr, "listen address")
		pidFile := fs.String("pid", defaultDaemonPID, "PID file path")
		logFile := fs.String("log", defaultDaemonLog, "log file path")
		_ = fs.Parse(os.Args[2:])
		if err := RunDaemon(*listen, *pidFile, *logFile); err != nil {
			fmt.Fprintf(os.Stderr, "usbip daemon: %v\n", err)
			os.Exit(1)
		}

	case "status":
		fs := flag.NewFlagSet("status", flag.ExitOnError)
		asJSON := fs.Bool("json", true, "emit JSON snapshot")
		_ = fs.Parse(os.Args[2:])
		if *asJSON {
			if err := printStatusJSON(); err != nil {
				fmt.Fprintf(os.Stderr, "usbip status: %v\n", err)
				os.Exit(1)
			}
			return
		}
		snap := BuildStatusSnapshot()
		fmt.Printf("Modules: core=%v client=%v host=%v\n", snap.Modules.Core, snap.Modules.Client, snap.Modules.Host)
		fmt.Printf("Daemon:  running=%v pid=%d listen=%s peers=%d\n",
			snap.Host.Daemon.Running, snap.Host.Daemon.PID, snap.Host.Daemon.Listen, snap.Host.ActiveTCPPeers)
		fmt.Printf("Client:  HS %d/%d, SS %d/%d\n",
			snap.Client.HSUsed, snap.Client.HSTotal, snap.Client.SSUsed, snap.Client.SSTotal)
		fmt.Printf("Host:    %d local OTG device(s)\n", len(snap.Host.Devices))

	default:
		usage()
	}
}
