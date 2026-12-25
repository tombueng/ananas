package journal

import (
	"context"
	"testing"

	"nasportal/internal/model"
)

func TestParse(t *testing.T) {
	out := []byte(`{"__REALTIME_TIMESTAMP":"1795824000123456","PRIORITY":"6","SYSLOG_IDENTIFIER":"smbd","_PID":"812","MESSAGE":"smbd version 4.22.4 started."}
{"__REALTIME_TIMESTAMP":"1795824001000000","PRIORITY":"3","_COMM":"smbd","MESSAGE":[104,105,255]}
{"__REALTIME_TIMESTAMP":"1795824002000000","MESSAGE":null}
not json
`)
	l := Parse(out)
	if len(l) != 3 {
		t.Fatalf("lines: %+v", l)
	}
	if l[0].T != 1795824000123 || l[0].Priority != 6 || l[0].Identity != "smbd" || l[0].PID != "812" || l[0].Msg != "smbd version 4.22.4 started." {
		t.Errorf("0: %+v", l[0])
	}
	if l[1].Priority != 3 || l[1].Identity != "smbd" || l[1].Msg != "hi�" {
		t.Errorf("1: %+v", l[1])
	}
	if l[2].Priority != 6 || l[2].Msg != "" {
		t.Errorf("2: %+v", l[2])
	}
}

func TestOnlyConfiguredUnits(t *testing.T) {
	units := []string{"smbd.service", "btrbk.timer"}
	for _, u := range []string{"sshd.service", "smbd.service; rm -rf /", "-k", ""} {
		if _, err := Read(context.Background(), u, 10, units); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: expected invalid, got %v", u, err)
		}
	}
}
