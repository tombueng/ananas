package power

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// ParseMAC accepts aa:bb:cc:dd:ee:ff and aa-bb-cc-dd-ee-ff (six bytes).
func ParseMAC(s string) (net.HardwareAddr, error) {
	mac, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(mac) != 6 {
		return nil, fmt.Errorf("MAC address must look like aa:bb:cc:dd:ee:ff")
	}
	var zero, ones bool = true, true
	for _, b := range mac {
		zero = zero && b == 0
		ones = ones && b == 0xff
	}
	if zero || ones {
		return nil, fmt.Errorf("MAC address %s is not a device address", mac)
	}
	return mac, nil
}

// MagicPacket builds the 102 bytes of a Wake-on-LAN packet: six times 0xFF,
// then the MAC address sixteen times.
func MagicPacket(mac net.HardwareAddr) []byte {
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)
}

// SendWOL sends the packet as UDP broadcast to port 9 (broadcast "" = 255.255.255.255).
// It reaches the local network only; a broadcast does not cross the WireGuard tunnel.
func SendWOL(ctx context.Context, mac net.HardwareAddr, broadcast string) error {
	if broadcast == "" {
		broadcast = "255.255.255.255"
	}
	ip := net.ParseIP(broadcast)
	if ip == nil {
		return fmt.Errorf("broadcast address %q is not an IP address", broadcast)
	}
	return sendTo(ctx, mac, net.JoinHostPort(ip.String(), "9"))
}

func sendTo(ctx context.Context, mac net.HardwareAddr, addr string) error {
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	n, err := conn.Write(MagicPacket(mac))
	if err != nil {
		return err
	}
	if n != 102 {
		return fmt.Errorf("short write: %d bytes", n)
	}
	return nil
}

// Reachable tries a TCP connection (for the "is it up?" light of a peer).
func Reachable(ctx context.Context, host string, port int) bool {
	if host == "" {
		return false
	}
	if port == 0 {
		port = 22
	}
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		// a refused connection still means that the machine is up
		return strings.Contains(err.Error(), "refused")
	}
	c.Close()
	return true
}
