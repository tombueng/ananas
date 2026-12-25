package samba

import "testing"

// The split inserts include lines into the testparm output; that must not count as a change.
func TestWithoutIncludesIgnoresIncludeLines(t *testing.T) {
	before := "[share]\n\tpath = /volume1/share\n\tread only = No\n"
	after := "[share]\n\tpath = /volume1/share\n\tread only = No\n\tinclude = /etc/samba/freigaben.d/surveillance.conf\n"
	if withoutIncludes(before) != withoutIncludes(after) {
		t.Fatal("include-Zeile wird nicht ignoriert")
	}
	differently := "[share]\n\tpath = /volume1/anders\n\tread only = No\n"
	if withoutIncludes(before) == withoutIncludes(differently) {
		t.Fatal("real change not detected")
	}
}
