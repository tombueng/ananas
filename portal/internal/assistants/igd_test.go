package assistants

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Recorded router responses (UPnP, no login)
const (
	fbEntry = `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
<s:Body>
<u:GetGenericPortMappingEntryResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1">
<NewRemoteHost></NewRemoteHost>
<NewExternalPort>51820</NewExternalPort>
<NewProtocol>UDP</NewProtocol>
<NewInternalPort>51820</NewInternalPort>
<NewInternalClient>192.168.1.52</NewInternalClient>
<NewEnabled>1</NewEnabled>
<NewPortMappingDescription>Sicherungstunnel.Remote</NewPortMappingDescription>
<NewLeaseDuration>2690</NewLeaseDuration>
</u:GetGenericPortMappingEntryResponse>
</s:Body>
</s:Envelope>`
	fbFehler713 = `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
<s:Body>
<s:Fault>
<faultcode>s:Client</faultcode>
<faultstring>UPnPError</faultstring>
<detail>
<UPnPError xmlns="urn:schemas-upnp-org:control-1-0">
<errorCode>713</errorCode>
<errorDescription>SpecifiedArrayIndexInvalid</errorDescription>
</UPnPError>
</detail>
</s:Fault>
</s:Body>
</s:Envelope>`
	fbExternal = `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
<s:Body>
<u:GetExternalIPAddressResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1">
<NewExternalIPAddress>87.182.225.31</NewExternalIPAddress>
</u:GetExternalIPAddressResponse>
</s:Body>
</s:Envelope>`
	fbLine = `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
<s:Body>
<u:GetCommonLinkPropertiesResponse xmlns:u="urn:schemas-upnp-org:service:WANCommonInterfaceConfig:1">
<NewWANAccessType>DSL</NewWANAccessType>
<NewLayer1UpstreamMaxBitRate>41349000</NewLayer1UpstreamMaxBitRate>
<NewLayer1DownstreamMaxBitRate>180159000</NewLayer1DownstreamMaxBitRate>
<NewPhysicalLinkStatus>Up</NewPhysicalLinkStatus>
</u:GetCommonLinkPropertiesResponse>
</s:Body>
</s:Envelope>`
)

func TestParseSOAP(t *testing.T) {
	m, err := ParseSOAP([]byte(fbEntry))
	if err != nil {
		t.Fatal(err)
	}
	f := ShareOff(m)
	if f.External != 51820 || f.Intern != 51820 || f.Protocol != "UDP" || f.Target != "192.168.1.52" || !f.Active ||
		f.Description != "Sicherungstunnel.Remote" || f.RemainingTime != 2690 || f.Remote != "" {
		t.Fatalf("%+v", f)
	}
	_, err = ParseSOAP([]byte(fbFehler713))
	if e, ok := err.(*UPnPFailure); !ok || e.Code != 713 || e.Text != "SpecifiedArrayIndexInvalid" {
		t.Fatalf("fault: %v", err)
	}
	if _, err := ParseSOAP([]byte("<kaputt")); err == nil {
		t.Fatal("kaputtes XML angenommen")
	}
}

// fritzbox simulates the two control URLs and counts the requests.
func fritzbox(t *testing.T, entries []string) (*httptest.Server, *int) {
	n := 0
	idxRe := regexp.MustCompile(`<NewPortMappingIndex>(\d+)</NewPortMappingIndex>`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		body, _ := io.ReadAll(r.Body)
		action := r.Header.Get("SOAPAction")
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/xml") {
			http.Error(w, "bad", 400)
			return
		}
		switch {
		case r.URL.Path == "/igdupnp/control/WANIPConn1" && action == `"urn:schemas-upnp-org:service:WANIPConnection:1#GetGenericPortMappingEntry"`:
			m := idxRe.FindStringSubmatch(string(body))
			var i int
			fmt.Sscan(m[1], &i)
			if i >= len(entries) {
				w.WriteHeader(500)
				io.WriteString(w, fbFehler713)
				return
			}
			io.WriteString(w, entries[i])
		case r.URL.Path == "/igdupnp/control/WANIPConn1" && strings.HasSuffix(action, `#GetExternalIPAddress"`):
			io.WriteString(w, fbExternal)
		case r.URL.Path == "/igdupnp/control/WANCommonIFC1" && strings.HasSuffix(action, `WANCommonInterfaceConfig:1#GetCommonLinkProperties"`):
			io.WriteString(w, fbLine)
		default:
			http.Error(w, "unknown "+r.URL.Path+" "+action, 404)
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &n
}

func TestIGD(t *testing.T) {
	second := strings.NewReplacer("51820", "6281", "UDP", "TCP", "Sicherungstunnel.Remote", "Hyper Backup", "2690", "0").Replace(fbEntry)
	foreign := strings.NewReplacer("192.168.1.52", "192.168.1.48", "51820", "443", "UDP", "TCP", "Sicherungstunnel.Remote", "zweite fritzbox").Replace(fbEntry)
	ts, n := fritzbox(t, []string{fbEntry, second, foreign})
	g := IGD{Basis: ts.URL}
	ctx := context.Background()
	fs, err := g.Shares(ctx)
	if err != nil || len(fs) != 3 || *n != 4 {
		t.Fatalf("freigaben %v %d %+v", err, *n, fs)
	}
	ip, err := g.ExternalIP(ctx)
	if err != nil || ip != "87.182.225.31" {
		t.Fatal(ip, err)
	}
	l, err := g.Line(ctx)
	if err != nil || l.Up != 41349000 || l.Down != 180159000 || l.Kind != "DSL" || l.Status != "Up" {
		t.Fatal(l, err)
	}

	ports := []Port{{Port: 51820, Protocol: "UDP", Service: "WireGuard"}, {Port: 6281, Protocol: "TCP", Local: true}}
	Classify(fs, []string{"192.168.1.52"}, ports)
	if !fs[0].Own || !fs[0].Tunnel || fs[0].Listening == nil || !*fs[0].Listening || fs[0].Note != "" || fs[0].Service != "WireGuard" {
		t.Errorf("tunnel: %+v", fs[0])
	}
	if !fs[1].Own || fs[1].Tunnel || *fs[1].Listening || fs[1].Note != "closed" || fs[1].RemainingTime != 0 {
		t.Errorf("6281 (nur lokal): %+v", fs[1])
	}
	if fs[2].Own || fs[2].Listening != nil || fs[2].Note != "" || fs[2].Service != "HTTPS (nginx)" {
		t.Errorf("fremd: %+v", fs[2])
	}

	// router does not respond: error, no endless loop
	silent := IGD{Basis: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}}
	if _, err := silent.Shares(ctx); err == nil {
		t.Error("kein Fehler ohne Router")
	}
}

func TestStandardGatewayAndPorts(t *testing.T) {
	dir := t.TempDir()
	route := filepath.Join(dir, "route")
	// sample /proc/net/route
	os.WriteFile(route, []byte("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"+
		"br0\t00000000\t0101A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"+
		"wg-nas2\t00DAD50A\t00000000\t0001\t0\t0\t0\tFCFFFFFF\t0\t0\t0\n"+
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"), 0o644)
	if gw, dev := StandardGateway(route); gw != "192.168.1.1" || dev != "br0" {
		t.Fatalf("gateway %q %q", gw, dev)
	}
	if gw, _ := StandardGateway(filepath.Join(dir, "fehlt")); gw != "" {
		t.Fatal(gw)
	}
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	os.WriteFile(filepath.Join(dir, "tcp"), []byte(head+
		"   0: 00000000:1389 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1 1 0\n"+ // 5001 LISTEN
		"   1: 0100007F:2371 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1 0\n"+ // 9073 lokal
		"   2: 3400A8C0:1389 1E00A8C0:C350 01 00000000:00000000 00:00000000 00000000   998        0 3 1 0\n"), 0o644) // verbunden
	os.WriteFile(filepath.Join(dir, "tcp6"), []byte(head+
		"   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 4 1 0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "udp"), []byte(head+
		" 1366: 00000000:CA6C 00000000:0000 07 00000000:00000000 00:00000000 00000000   998        0 6177060 2 0 0\n"), 0o644)
	p := ListeningPorts(dir)
	want := "TCP/22/false/SSH TCP/5001/false/Portal TCP/9073/true/ UDP/51820/false/WireGuard"
	var got []string
	for _, x := range p {
		got = append(got, fmt.Sprintf("%s/%d/%v/%s", x.Protocol, x.Port, x.Local, x.Service))
	}
	if strings.Join(got, " ") != want {
		t.Fatalf("ports %v", got)
	}
}

func TestLiesPortForwardsWithoutGateway(t *testing.T) {
	dir := t.TempDir()
	route := filepath.Join(dir, "route")
	// public gateway: is not contacted
	os.WriteFile(route, []byte("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\nwan\t00000000\t08080808\t0003\t0\t0\t0\t00000000\n"), 0o644)
	p := LiesPortForwards(context.Background(), route, dir, nil, time.Now())
	if p.Failure != "no_gateway" || p.Reachable || p.Shares == nil || p.Listening == nil {
		t.Fatalf("%+v", p)
	}
}
