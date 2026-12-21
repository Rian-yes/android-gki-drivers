package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usbip - minimal static USB/IP client for Android GKI (vhci_hcd)

Usage:
  usbip list -r <host[:port]>
  usbip attach -r <host[:port]> -b <busid>
  usbip detach -p <port>
  usbip port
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

	default:
		usage()
	}
}
