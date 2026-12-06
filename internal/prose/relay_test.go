package prose

import "testing"

// TestPinMismatch: nothing pinned, or the pin equal to the contract this build
// serves, is no mismatch; any other pin gets the message that names both
// versions and the two ways out.
func TestPinMismatch(t *testing.T) {
	current, older := RelayContract, RelayContract-1
	if got := PinMismatch(nil); got != "" {
		t.Errorf("PinMismatch(nil) = %q, want none", got)
	}
	if got := PinMismatch(&current); got != "" {
		t.Errorf("PinMismatch(current) = %q, want none", got)
	}
	want := "this project pins relay v12, but this slicer serves relay v13. " +
		"Install a slicer that serves relay v12, or, once the tools that consume the " +
		"contract follow v13, run `slicer config relay_contract 13`"
	if RelayContract != 13 {
		t.Fatalf("RelayContract = %d; the message below is written for 13", RelayContract)
	}
	if got := PinMismatch(&older); got != want {
		t.Errorf("PinMismatch(12) = %q\nwant %q", got, want)
	}
}
