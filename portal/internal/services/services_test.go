package services

import "testing"

func TestParse(t *testing.T) {
	out := "Id=smbd.service\nDescription=Samba SMB Daemon\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nMainPID=812\nMemoryCurrent=23068672\nActiveEnterTimestampMonotonic=20000000\n\n" +
		"Id=nope.service\nDescription=nope.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nMainPID=0\nMemoryCurrent=[not set]\n"
	s := Parse(out, 100)
	if len(s) != 2 || s[0].Unit != "smbd.service" || s[0].MainPID != 812 || s[0].Memory != 23068672 || s[0].Since == 0 {
		t.Fatalf("parse: %+v", s)
	}
	if s[1].Load != "not-found" || s[1].Memory != 0 {
		t.Fatalf("second: %+v", s[1])
	}
}

func TestParseTimer(t *testing.T) {
	ti := ParseTimer("btrbk.timer", "LoadState=loaded\nActiveState=active\nLastTriggerUSec=@1795824000\nNextElapseUSecRealtime=@1795827600\n")
	if !ti.Found || ti.Active != "active" || ti.Last != 1795824000 || ti.Next != 1795827600 {
		t.Fatalf("%+v", ti)
	}
	if ti := ParseTimer("x.timer", "LoadState=not-found\nActiveState=inactive\nLastTriggerUSec=n/a\nNextElapseUSecRealtime=\n"); ti.Found || ti.Last != 0 {
		t.Fatalf("%+v", ti)
	}
}
