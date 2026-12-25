package tunnelaccess

import (
	"os"
	"testing"
)

// TUNNELZUGANG_DUMP=<dir> writes the generated files (for a manual `nft -c`).
func TestDump(t *testing.T) {
	dir := os.Getenv("TUNNELZUGANG_DUMP")
	if dir == "" {
		t.Skip("TUNNELZUGANG_DUMP not set")
	}
	for _, s := range Levels {
		txt, _ := Render(s, params())
		if err := os.WriteFile(dir+"/"+s+".nft", []byte(txt), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
