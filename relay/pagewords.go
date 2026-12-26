//go:build !js

package relay

// kakel on the phone (review/phone-kakel-plan.md, "What passes between the
// page, the hub and a computer"). The hub knocks a computer for the phone's
// page with the phone's ID and the address PageAddr, on a control socket that
// said page=1 (NetworkClient.Page). The computer checks the knock against its
// own roster, and refuses it with one of the words below, or takes the stream,
// which carries one serve connection. The hub closes the page's WebSocket with
// code 4000 and the reason PageClosing gives.

// PageAddr is the address a knock for the phone's page has, in place of an
// address of the phones' map.
const PageAddr = "kakel"

// The words a computer refuses a knock for the page with, beside
// RefuseEverythingOff and RefuseBusy.
const (
	// RefusePageNotAllowed says the phone may not use this computer.
	RefusePageNotAllowed = "that phone may not use this computer"
	// RefusePageBehind says this computer's roster has no such phone, or no
	// such hub ticked: it may be behind, and hear of them once it syncs.
	RefusePageBehind = "this computer hasn't heard of that phone, or that the hub shows kakel"
	// RefusePageOld says a newer kakel wrote what the phone may use, and
	// this one can't read it.
	RefusePageOld = "a newer kakel wrote what that phone may use; update kakel on this computer"
)

// The reasons the hub closes the page's WebSocket with, after code 4000.
const (
	PageOffline       = "offline"
	PageOld           = "old"
	PageNotAllowed    = "not-allowed"
	PageBehind        = "behind"
	PageEverythingOff = "everything-off"
	PageBusy          = "busy"
)

// PageClosing is the reason the hub closes the page's WebSocket with for a
// computer that refused the knock with why. A refusal it has no word for is
// not-allowed.
func PageClosing(why string) string {
	switch why {
	case RefusePageBehind, RefusePhoneNotIn:
		return PageBehind
	case RefusePageOld:
		return PageOld
	case RefuseEverythingOff:
		return PageEverythingOff
	case RefuseBusy:
		return PageBusy
	}
	return PageNotAllowed
}
