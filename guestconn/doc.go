// Package guestconn is a guest's end of a window shared by a link: what
// the guest's page (package guestview) is told of the window, and what it
// does there. It runs on package serve. In a browser it is the web
// client's, and in kakel the window a link opens in.
//
// Dial reaches the host through whatever carries the link, a stream
// through the relay. It signs in as BackUser, offering the guest's own
// key and then the link's: the first comes back to a seat the guest
// had, and the second, used once, makes one. It hands the host the
// guest's own key, so a lost connection or a reload comes back.
//
//	s, err := guestconn.Dial(ctx, reach, guestconn.Options{Secret: secret, Key: key})
//	if s.View().Phase == guestconn.PhaseJoin {
//		err = s.Join(ctx, name, about)
//	}
//	pane, err := s.Pane(ctx, id)
//
// View says how far the guest has come, and, once in, the window as a
// State: what serve says of it (the layout, the theme, where the host
// is, who sets the size, whether the guest may type) with what the
// share says of itself (its panes, its folder, how long it waits for a
// guest who is away). Changed has a value each time it changes.
//
// Pane is a pane as screens, at the host's size, which Fit asks the host
// to change. Follow, Focus and Shown say where the guest is and what its
// page shows. Leave ends it for good. A browser gives Go one thread, so
// nothing here that a page calls as it draws waits: what it says goes
// out on a goroutine of its own, the latest only.
//
// Package guest, which this replaces, spoke a protocol of its own. A
// host of that kind, and a guest of that kind meeting this host, are
// each told the other runs another version of kakel: a *VersionError.
package guestconn
