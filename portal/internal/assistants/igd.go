package assistants

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------- UPnP-IGD (read only, no login) ----------------

const (
	igdPathConn   = "/igdupnp/control/WANIPConn1"
	igdPathCommon = "/igdupnp/control/WANCommonIFC1"
	svcConn       = "urn:schemas-upnp-org:service:WANIPConnection:1"
	svcCommon     = "urn:schemas-upnp-org:service:WANCommonInterfaceConfig:1"
	// the overview reads no more entries than this (protection against endless loops)
	maxShares = 128
)

// IGD queries the router via SOAP. Base is http://<gateway>:49000.
type IGD struct {
	Basis string
	HTTP  *http.Client
}

// UPnPFailure: SOAP fault with UPnP error code (713 = invalid index, end of list).
type UPnPFailure struct {
	Code   int
	Text   string
	Status int
}

func (e *UPnPFailure) Error() string {
	return fmt.Sprintf("UPnP error %d %s (HTTP %d)", e.Code, e.Text, e.Status)
}

func soapBody(service, action, args string) string {
	return `<?xml version="1.0"?>` + "\n" +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">` +
		`<s:Body><u:` + action + ` xmlns:u="` + service + `">` + args + `</u:` + action + `></s:Body></s:Envelope>`
}

// ParseSOAP reads the response fields (elements under <…Response>) or the fault.
func ParseSOAP(data []byte) (map[string]string, error) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	out := map[string]string{}
	var stack []string
	var fault *UPnPFailure
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("SOAP: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			if t.Name.Local == "Fault" {
				fault = &UPnPFailure{}
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) < 2 {
				continue
			}
			v := strings.TrimSpace(string(t))
			name, parent := stack[len(stack)-1], stack[len(stack)-2]
			switch {
			case fault != nil && name == "errorCode":
				fault.Code, _ = strconv.Atoi(v)
			case fault != nil && name == "errorDescription":
				fault.Text = v
			case strings.HasSuffix(parent, "Response"):
				out[name] = v
			}
		}
	}
	if fault != nil {
		return nil, fault
	}
	return out, nil
}

func (g IGD) call(ctx context.Context, path, service, action, args string) (map[string]string, error) {
	hc := g.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.Basis+path, strings.NewReader(soapBody(service, action, args)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+service+"#"+action+`"`)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	m, err := ParseSOAP(data)
	if f, ok := err.(*UPnPFailure); ok {
		f.Status = resp.StatusCode
		return nil, f
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return m, nil
}

// Share: one port forwarding of the router.
type Share struct {
	External      int    `json:"external"`
	Protocol      string `json:"protocol"`
	Intern        int    `json:"internal"`
	Target        string `json:"target"`
	Active        bool   `json:"active"`
	Description   string `json:"description"`
	RemainingTime int    `json:"remaining_time"` // seconds, 0 = permanent
	Remote        string `json:"remote,omitempty"`
	Own           bool   `json:"own"`       // target is this device
	Tunnel        bool   `json:"tunnel"`    // description "Sicherungstunnel …"
	Listening     *bool  `json:"listening"` // only for own forwardings
	Service       string `json:"service,omitempty"`
	Note          string `json:"note,omitempty"` // "closed": nothing listens behind it
}

// ShareOff converts the fields of GetGenericPortMappingEntry.
func ShareOff(m map[string]string) Share {
	f := Share{Protocol: strings.ToUpper(m["NewProtocol"]), Target: m["NewInternalClient"],
		Description: m["NewPortMappingDescription"], Remote: m["NewRemoteHost"], Active: m["NewEnabled"] == "1"}
	f.External, _ = strconv.Atoi(m["NewExternalPort"])
	f.Intern, _ = strconv.Atoi(m["NewInternalPort"])
	f.RemainingTime, _ = strconv.Atoi(m["NewLeaseDuration"])
	return f
}

// Shares reads all port forwardings (index 0, 1, … until error 713).
func (g IGD) Shares(ctx context.Context) ([]Share, error) {
	out := []Share{}
	for i := 0; i < maxShares; i++ {
		m, err := g.call(ctx, igdPathConn, svcConn, "GetGenericPortMappingEntry", "<NewPortMappingIndex>"+strconv.Itoa(i)+"</NewPortMappingIndex>")
		if f, ok := err.(*UPnPFailure); ok && (f.Code == 713 || f.Code == 714) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, ShareOff(m))
	}
	return out, nil
}

// ExternalIP: GetExternalIPAddress.
func (g IGD) ExternalIP(ctx context.Context) (string, error) {
	m, err := g.call(ctx, igdPathConn, svcConn, "GetExternalIPAddress", "")
	if err != nil {
		return "", err
	}
	return m["NewExternalIPAddress"], nil
}

// Line: GetCommonLinkProperties.
type Line struct {
	Kind   string `json:"type"`
	Up     int64  `json:"up"`   // bit/s
	Down   int64  `json:"down"` // bit/s
	Status string `json:"status"`
}

func (g IGD) Line(ctx context.Context) (Line, error) {
	m, err := g.call(ctx, igdPathCommon, svcCommon, "GetCommonLinkProperties", "")
	if err != nil {
		return Line{}, err
	}
	l := Line{Kind: m["NewWANAccessType"], Status: m["NewPhysicalLinkStatus"]}
	l.Up, _ = strconv.ParseInt(m["NewLayer1UpstreamMaxBitRate"], 10, 64)
	l.Down, _ = strconv.ParseInt(m["NewLayer1DownstreamMaxBitRate"], 10, 64)
	return l, nil
}

// ---------------- this device ----------------

// StandardGateway reads the IPv4 default gateway from /proc/net/route.
func StandardGateway(routeFile string) (string, string) {
	f, err := os.Open(routeFile)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	best := -1
	gw, dev := "", ""
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 8 || fl[1] != "00000000" || fl[7] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseUint(fl[3], 16, 32)
		if flags&0x2 == 0 { // RTF_GATEWAY
			continue
		}
		metric, _ := strconv.Atoi(fl[6])
		b, err := hex.DecodeString(fl[2])
		if err != nil || len(b) != 4 {
			continue
		}
		if best < 0 || metric < best {
			best = metric
			gw = net.IPv4(b[3], b[2], b[1], b[0]).String()
			dev = fl[0]
		}
	}
	return gw, dev
}

// Port: a listening socket of this device.
type Port struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Local    bool   `json:"local"` // only 127.0.0.1/::1
	Service  string `json:"service,omitempty"`
}

// ListeningPorts reads /proc/net/{tcp,tcp6,udp,udp6} (TCP: LISTEN, UDP: without remote peer).
func ListeningPorts(procNet string) []Port {
	seen := map[string]*Port{}
	for _, f := range []struct{ file, proto string }{{"tcp", "TCP"}, {"tcp6", "TCP"}, {"udp", "UDP"}, {"udp6", "UDP"}} {
		data, err := os.ReadFile(procNet + "/" + f.file)
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			fl := strings.Fields(line)
			if i == 0 || len(fl) < 4 {
				continue
			}
			if f.proto == "TCP" && fl[3] != "0A" {
				continue
			}
			if f.proto == "UDP" && !strings.HasSuffix(fl[2], ":0000") {
				continue
			}
			addr, portHex, ok := strings.Cut(fl[1], ":")
			if !ok {
				continue
			}
			p, err := strconv.ParseUint(portHex, 16, 16)
			if err != nil || p == 0 {
				continue
			}
			local := addr == "0100007F" || addr == "00000000000000000000000001000000"
			key := f.proto + "/" + strconv.Itoa(int(p))
			if x, ok := seen[key]; ok {
				x.Local = x.Local && local
				continue
			}
			seen[key] = &Port{Port: int(p), Protocol: f.proto, Local: local, Service: KnownService(f.proto, int(p))}
		}
	}
	out := make([]Port, 0, len(seen))
	for _, p := range seen {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Protocol < out[j].Protocol
	})
	return out
}

var known = map[string]string{
	"TCP/22": "SSH", "TCP/80": "HTTP (nginx)", "TCP/443": "HTTPS (nginx)", "TCP/445": "Samba", "TCP/139": "Samba",
	"TCP/2200": "SSH (Rettung)", "TCP/2283": "Immich", "TCP/5000": "Portal (HTTP)", "TCP/5001": "Portal",
	"TCP/5002": "Arcane", "TCP/5003": "Dateimanager", "TCP/5011": "Portal nas2", "TCP/8123": "Home Assistant",
	"TCP/8443": "Home Assistant (HTTPS)", "TCP/9090": "Cockpit", "TCP/8000": "Paperless", "UDP/51820": "WireGuard",
	"UDP/5353": "mDNS", "UDP/137": "NetBIOS", "UDP/138": "NetBIOS", "TCP/3000": "teddycloud",
}

// KnownService names the usual service of a port ("" = unknown).
func KnownService(proto string, port int) string {
	return known[proto+"/"+strconv.Itoa(port)]
}

// OwnIPv4 returns the IPv4 addresses of the interfaces (without loopback).
func OwnIPv4() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// IsTunnel: forwarding of the backup tunnel (the router replaces spaces in the description with dots).
func IsTunnel(description string) bool {
	return strings.HasPrefix(strings.ToLower(description), "sicherungstunnel")
}

// Classify assigns the forwardings to this device and its services.
func Classify(fs []Share, ownIPs []string, ports []Port) {
	own := map[string]bool{}
	for _, ip := range ownIPs {
		own[ip] = true
	}
	listen := map[string]Port{}
	for _, p := range ports {
		listen[p.Protocol+"/"+strconv.Itoa(p.Port)] = p
	}
	for i := range fs {
		f := &fs[i]
		f.Tunnel = IsTunnel(f.Description)
		f.Own = own[f.Target]
		if f.Service == "" {
			f.Service = KnownService(f.Protocol, f.Intern)
		}
		if !f.Own {
			continue
		}
		p, ok := listen[f.Protocol+"/"+strconv.Itoa(f.Intern)]
		l := ok && !p.Local
		f.Listening = &l
		if !l {
			f.Note = "closed"
		}
		if ok && p.Service != "" {
			f.Service = p.Service
		}
	}
}

// PortForwards: everything for the overview page.
type PortForwards struct {
	At         int64    `json:"time"`
	Gateway    string   `json:"gateway"`
	Cut        string   `json:"interface"`
	Reachable  bool     `json:"reachable"`
	Failure    string   `json:"error,omitempty"`
	ExternalIP string   `json:"external_ip,omitempty"`
	Line       *Line    `json:"line,omitempty"`
	Shares     []Share  `json:"forwards"`
	OwnIPs     []string `json:"own_ips"`
	Listening  []Port   `json:"listening"`
}

// LiesPortForwards queries the default gateway. Only private IPv4 gateways
// are contacted.
func LiesPortForwards(ctx context.Context, routeFile, procNet string, hc *http.Client, now time.Time) PortForwards {
	p := PortForwards{At: now.Unix(), Shares: []Share{}, OwnIPs: OwnIPv4(), Listening: ListeningPorts(procNet)}
	if p.OwnIPs == nil {
		p.OwnIPs = []string{}
	}
	p.Gateway, p.Cut = StandardGateway(routeFile)
	ip := net.ParseIP(p.Gateway)
	if ip == nil || !ip.IsPrivate() {
		p.Failure = "no_gateway"
		return p
	}
	g := IGD{Basis: "http://" + p.Gateway + ":49000", HTTP: hc}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	fs, err := g.Shares(ctx)
	if err != nil && len(fs) == 0 {
		p.Failure = err.Error()
		return p
	}
	p.Reachable = true
	p.Shares = fs
	if ext, err := g.ExternalIP(ctx); err == nil {
		p.ExternalIP = ext
	}
	if l, err := g.Line(ctx); err == nil {
		p.Line = &l
	}
	Classify(p.Shares, p.OwnIPs, p.Listening)
	return p
}

// ---------------- UPnP-IGD (writing, only for configured forwards) ----------------

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// AddMapping creates or renews (the router overwrites the same external
// port and protocol) a forward. lease is in seconds, 0 = permanent.
func (g IGD) AddMapping(ctx context.Context, s Share, lease int) error {
	args := "<NewRemoteHost></NewRemoteHost>" +
		"<NewExternalPort>" + strconv.Itoa(s.External) + "</NewExternalPort>" +
		"<NewProtocol>" + strings.ToUpper(s.Protocol) + "</NewProtocol>" +
		"<NewInternalPort>" + strconv.Itoa(s.Intern) + "</NewInternalPort>" +
		"<NewInternalClient>" + xmlEscape(s.Target) + "</NewInternalClient>" +
		"<NewEnabled>1</NewEnabled>" +
		"<NewPortMappingDescription>" + xmlEscape(s.Description) + "</NewPortMappingDescription>" +
		"<NewLeaseDuration>" + strconv.Itoa(lease) + "</NewLeaseDuration>"
	_, err := g.call(ctx, igdPathConn, svcConn, "AddPortMapping", args)
	return err
}

// DeleteMapping removes the forward of this external port. Error 714 (no such
// entry) counts as success: the goal "it is gone" is reached.
func (g IGD) DeleteMapping(ctx context.Context, protocol string, external int) error {
	args := "<NewRemoteHost></NewRemoteHost><NewExternalPort>" + strconv.Itoa(external) +
		"</NewExternalPort><NewProtocol>" + strings.ToUpper(protocol) + "</NewProtocol>"
	_, err := g.call(ctx, igdPathConn, svcConn, "DeletePortMapping", args)
	if f, ok := err.(*UPnPFailure); ok && f.Code == 714 {
		return nil
	}
	return err
}

// ExternalIPv6: AVM extension X_AVM_DE_GetExternalIPv6Address (address of the
// router on the internet side; "" if the connection has no IPv6).
func (g IGD) ExternalIPv6(ctx context.Context) (string, error) {
	m, err := g.call(ctx, igdPathConn, svcConn, "X_AVM_DE_GetExternalIPv6Address", "")
	if err != nil {
		return "", err
	}
	return m["NewExternalIPv6Address"], nil
}

// OwnIPv4On returns the first IPv4 address of the interface ("" if none).
func OwnIPv4On(iface string) string {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	return ""
}

// OpenGateway builds the IGD client for the private IPv4 default gateway
// (the router, UPnP on port 49000) and returns it with the gateway address and
// the interface name.
func OpenGateway(routeFile string, hc *http.Client) (IGD, string, string, error) {
	gw, dev := StandardGateway(routeFile)
	if ip := net.ParseIP(gw); ip == nil || !ip.IsPrivate() {
		return IGD{}, "", "", fmt.Errorf("no_gateway")
	}
	return IGD{Basis: "http://" + gw + ":49000", HTTP: hc}, gw, dev, nil
}
