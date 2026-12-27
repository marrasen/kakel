// Package phoneconn holds the connections of kakel's page on a phone: one
// serve connection to each of the user's computers that the phone may use,
// carried by the hub that showed the page (review/phone-kakel-plan.md,
// "Reaching a computer" and "What passes between the page, the hub and a
// computer").
//
// The page makes a Conns and runs it for as long as it is open:
//
//	c := phoneconn.New(phoneconn.Config{Net: hub, Store: kept, Hub: "10.98.100.1"})
//	go c.Run(ctx)
//	for range c.Changed() {
//		v := c.View()
//		// draw v.Computers, each by its State
//	}
//
// It asks the hub which computers there are as the page comes into sight,
// and every 15 seconds while it is in sight, and never while it is out of
// it. It opens a connection to each that the hub says is online and new
// enough, signing in with the browser's own key (Key), and opens it again
// after sleep, a lost network or a restart of the hub or of kakel, waiting
// longer between tries up to a limit. A computer that refused the phone is
// not tried again by itself, and a PIN or a pairing secret is sent once:
// each wrong try counts. A PIN is held in memory only while it signs in to
// the computers that ask for it, and never kept.
//
// Out of sight for a minute, the page closes its connections, and opens
// them again as it is back: a computer counts an open connection as its
// PIN in use, and asks for it again only 15 minutes after the last one
// ended.
//
// Each computer has a State the page draws, and the name it gave itself in
// its connection, or the last one kept in the browser. A computer that
// fails, of another version, slow or sending what isn't serve, fails
// alone.
//
// What is the browser's, its WebSocket, fetch, what it keeps, whether the
// page is in sight, comes in through Net and Store and the calls of Conns,
// so that all of this runs in go test too.
package phoneconn
