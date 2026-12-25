package vms

import "testing"

func TestParseDomifaddr(t *testing.T) {
	out := " vnet0      52:54:00:aa:bb:cc    ipv4         192.168.1.147/24\n" +
		" -          -                    ipv6         fe80::1234/64\n" +
		" -          -                    ipv6         2001:db8::147/64\n" +
		" lo         00:00:00:00:00:00    ipv4         127.0.0.1/8\n" +
		" vnet0      52:54:00:aa:bb:cc    ipv4         192.168.1.147/24\n"
	got := ParseDomifaddr(out)
	if len(got) != 2 || got[0] != "192.168.1.147" || got[1] != "2001:db8::147" {
		t.Fatalf("%v", got)
	}
	if ParseDomifaddr("") != nil && len(ParseDomifaddr("")) != 0 {
		t.Fatal("empty")
	}
}
