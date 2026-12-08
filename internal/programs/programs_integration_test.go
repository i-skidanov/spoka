//go:build integration

package programs

import (
	"testing"
	"time"

	"github.com/i-skidanov/spoka/internal/devices"
)

func TestLister_DumpOnRealPipeWire_ParsesToAtLeastOnePhysicalMic(t *testing.T) {
	out, err := Lister{Timeout: 5 * time.Second}.Dump()
	if err != nil {
		t.Fatalf("Dump() error = %q, want nil", err)
	}

	mics, err := devices.Parse(out)

	if err != nil || len(mics) == 0 {
		t.Errorf("devices.Parse(real pw-dump) = %v, %v; want at least one physical mic and a nil error", mics, err)
	}
}
