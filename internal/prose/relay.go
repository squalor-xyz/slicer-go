package prose

import "strconv"

// RelayContract is the relay contract this build serves, Python ai.py's
// RELAY_CONTRACT. A project may pin another one with `slicer config
// relay_contract`.
const RelayContract = 13

// PinMismatch is Python ai.pin_mismatch: the refusal message when a project
// pins a relay contract other than the one this build serves, or "" when
// nothing is pinned or the pin matches. slicer never serves an older
// contract's text, so a mismatch is a refusal where the contract is served and
// a warning in check. The message names both versions and the two ways out.
func PinMismatch(pinned *int) string {
	if pinned == nil || *pinned == RelayContract {
		return ""
	}
	then, now := strconv.Itoa(*pinned), strconv.Itoa(RelayContract)
	return "this project pins relay v" + then + ", but this slicer serves relay v" + now + ". " +
		"Install a slicer that serves relay v" + then + ", or, once the tools that consume the " +
		"contract follow v" + now + ", run `slicer config relay_contract " + now + "`"
}
