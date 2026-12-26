//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/network"
)

// NetworkClient reaches a network relay as one key: a kakel's device
// key, or an invite's enrolment key while the kakel joins. It is safe to
// use from many goroutines.
type NetworkClient struct {
	// Addr is where the relay listens, as host:port.
	Addr string
	// Pin is the SHA-256 of the relay's certificate, from the roster or
	// the invite. A relay showing another certificate is not talked to.
	Pin []byte
	// Key is the key the kakel shows the relay.
	Key ed25519.PrivateKey
	// Dial makes the connection to the relay. A nil one dials from this
	// machine.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Proxy picks the HTTP proxy to reach the relay through, as
	// Dialer's does. A nil one goes straight to the relay.
	Proxy func(*http.Request) (*url.URL, error)
	// Hub, when not nil, is the way there over QUIC. Dial and Proxy are
	// used only for TCP, when Hub.TCP says the relay has it too: neither
	// carries UDP. Addr still names the relay.
	Hub *HubWay
	// Verified, when not nil, is told the two ends of each connection
	// to the relay once its certificate matched the pin: where it went
	// out from, and where the relay answered. Never for a connection
	// whose certificate didn't match.
	Verified func(local, remote net.Addr)
	// Phones opens the control socket as control?phones=1&asks=1: the
	// kakel takes phone streams, answers at which ports it offers
	// what its addresses lead to, and, an admin, takes the phones' status (EventPhones). A
	// relay too old to know either ignores it.
	Phones bool
	// Page adds page=1 to Phones: the kakel takes the knocks of the
	// phone's page, at the address PageAddr (wgkakel.go). A relay too old
	// to know it ignores it, and knocks it for none.
	Page bool
	// alsoSays is more of the control socket's query, after phones=1 and
	// page=1: what a test has a kakel say.
	alsoSays string
	// Names names a kakel by its device ID, as a stream to it that breaks
	// says (FarLostError); "" or a nil Names names none.
	Names func(device string) string

	once   sync.Once
	dialer Dialer
	// copies is dialer for file copies and phones, which over QUIC have a
	// connection of their own, and tickets the knocks to answer with it.
	copies  Dialer
	tickets copyTickets
	client  *http.Client
	err     error
}

// ErrNetRefused is what a push the relay turned away is: see
// *NetRefusedError for why, and what it holds.
var ErrNetRefused = errors.New("the hub refused it")

// NetRefusedError is a push the relay turned away, with its answer.
type NetRefusedError struct {
	Status int
	NetRefused
}

func (e *NetRefusedError) Error() string {
	why := e.Why
	if why == claimRefused {
		// The words on the wire say relay, as older kakels compare them;
		// a person reads hub.
		why = claimRefusedHub
	}
	return "the hub refused it: " + why
}

// Is makes errors.Is(err, ErrNetRefused) true.
func (e *NetRefusedError) Is(target error) bool { return target == ErrNetRefused }

// Conflict reports whether the relay holds something else than the push
// was made on: pull, merge and push again.
func (e *NetRefusedError) Conflict() bool { return e.Status == http.StatusConflict }

// NetStatusError is a door's answer other than yes, in the relay's
// words, with its HTTP status: 404 for a door the relay doesn't have,
// 429 for one asked too often.
type NetStatusError struct {
	Status int
	err    error
}

func (e *NetStatusError) Error() string { return e.err.Error() }
func (e *NetStatusError) Unwrap() error { return e.err }

// where names the relay in an error: its Addr, or for a hub's made-up
// one (network.HubAddress), which means nothing to a person, the UDP
// address it is tried at first.
func (c *NetworkClient) where() string {
	if !network.MadeUp(c.Addr) {
		return c.Addr
	}
	if c.Hub != nil && c.Hub.Addr != "" {
		return c.Hub.Addr + ", UDP"
	}
	return "the hub"
}

// setup makes the TLS and HTTP the client uses, once.
func (c *NetworkClient) setup() error {
	c.once.Do(func() {
		cfg, err := clientTLS(c.Pin, c.Key)
		if err != nil {
			c.err = err
			return
		}
		c.dialer = Dialer{Proxy: c.Proxy, Dial: refuseMadeUp(c.Dial), tls: cfg, verified: c.Verified}
		way := c.Hub
		if way != nil && (way.TCP || way.TCPLast) && network.MadeUp(c.Addr) && len(way.TCPAt) == 0 {
			// A made-up address with no public name for TCP has no
			// TCP to race: UDP alone.
			w := *way
			w.TCP, w.TCPFirst, w.TCPLast = false, false, false
			way = &w
		}
		if way != nil {
			if _, c.err = newHubDoor(way.Door); c.err != nil {
				return
			}
			pool := way.Pool
			if pool == nil {
				pool = &HubPool{}
			}
			on := func(lane hubLane) Dialer {
				if way.TCP || way.TCPLast {
					return Dialer{tls: cfg, dialTLS: c.raceTLS(way, pool, cfg, lane)}
				}
				return Dialer{tls: cfg, verified: c.Verified, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return pool.dial(ctx, way, c.Pin, c.Key, lane)
				}}
			}
			c.dialer, c.copies = on(laneTyping), on(laneCopies)
		} else {
			c.copies = c.dialer
		}
		tr := c.dialer.transport()
		tr.DisableKeepAlives = false
		tr.MaxIdleConnsPerHost = 4
		tr.IdleConnTimeout = 30 * time.Second
		c.client = &http.Client{Transport: tr, Timeout: replyWithin,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	})
	return c.err
}

// Close lets go of the connections kept for requests. Streams opened
// are the caller's to close.
func (c *NetworkClient) Close() {
	if c.client != nil {
		c.client.CloseIdleConnections()
	}
}

// to is the URL of a door, which may end in a query.
func (c *NetworkClient) to(door string) string {
	path, query, _ := strings.Cut(door, "?")
	return (&url.URL{Scheme: "https", Host: c.Addr, Path: "/" + path, RawQuery: query}).String()
}

// Sending is asked before each request of a kakel, with the key it shows, and
// does nothing. A test sets it as it starts, to have a kakel stop between two
// requests: whatever it says is the request's error, and nothing is sent.
var Sending = func(key ed25519.PrivateKey, door string) error { return nil }

// Answered is Sending for the answer: whatever it says is the request's error, as
// when the relay did what it was asked, and the answer never came.
var Answered = func(key ed25519.PrivateKey, door string) error { return nil }

// do makes one request to a door, with in as its JSON body when it is
// not nil, and reads a JSON answer into out when out is not nil.
func (c *NetworkClient) do(ctx context.Context, method, door string, in, out any) (int, error) {
	return c.doMost(ctx, method, door, in, out, 0)
}

// doMost is do with an answer of at most most bytes read, 0 for any.
func (c *NetworkClient) doMost(ctx context.Context, method, door string, in, out any, most int64) (int, error) {
	if err := Sending(c.Key, door); err != nil {
		return 0, err
	}
	if err := c.setup(); err != nil {
		return 0, err
	}
	further, over := asking(ctx)
	defer over()
	var body io.Reader
	switch b := in.(type) {
	case nil:
	case []byte:
		body = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(raw)
	}
	// Whether the request went out on a new connection whose TLS
	// handshake passed, and whether the relay answered a byte: see
	// cutAtSignIn.
	var fresh, heard atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				further()
			}
		},
		GotConn:              func(i httptrace.GotConnInfo) { fresh.Store(!i.Reused); further() },
		GotFirstResponseByte: func() { heard.Store(true); further() },
	})
	req, err := http.NewRequestWithContext(ctx, method, c.to(door), body)
	if err != nil {
		return 0, err
	}
	if get := req.GetBody; get != nil {
		req.Body = heardReader{req.Body, further}
		req.GetBody = func() (io.ReadCloser, error) {
			b, err := get()
			return heardReader{b, further}, err
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		err = unsaid(err)
		if fresh.Load() && !heard.Load() && cutShort(err) {
			err = &cutAtSignIn{err}
		}
		return 0, fmt.Errorf("hub %s: %w", c.where(), err)
	}
	resp.Body = heardReader{resp.Body, further}
	defer func() { _ = resp.Body.Close() }()
	if err := Answered(c.Key, door); err != nil {
		return 0, fmt.Errorf("hub %s: %w", c.where(), err)
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode >= 300 {
		if kind == "application/json" {
			var r NetRefused
			if json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&r) == nil {
				return resp.StatusCode, &NetRefusedError{Status: resp.StatusCode, NetRefused: r}
			}
		}
		return resp.StatusCode, &NetStatusError{Status: resp.StatusCode, err: fmt.Errorf("hub %s: %w", c.where(), said(resp, nil))}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	if b, ok := out.(*[]byte); ok {
		*b, err = io.ReadAll(io.LimitReader(resp.Body, mostEnrolment))
		return resp.StatusCode, err
	}
	// All of it first: a decoder that reads a large answer a little at a time
	// goes over what it has again and again.
	var from io.Reader = resp.Body
	if most > 0 {
		from = io.LimitReader(resp.Body, most+1)
	}
	raw, err := io.ReadAll(from)
	if err == nil && most > 0 && int64(len(raw)) > most {
		err = fmt.Errorf("more than %d bytes", most)
	}
	if err == nil {
		err = json.Unmarshal(raw, out)
	}
	if err != nil {
		return resp.StatusCode, fmt.Errorf("hub %s: a garbled answer: %w", c.where(), err)
	}
	return resp.StatusCode, nil
}

// Rosters fetches the roster versions after version after (all of them
// for 0), and the recovery vouch.
func (c *NetworkClient) Rosters(ctx context.Context, after uint64) (RosterPull, error) {
	var out RosterPull
	_, err := c.do(ctx, http.MethodGet, netRoster+"?after="+strconv.FormatUint(after, 10), nil, &out)
	return out, err
}

// RostersHeld is Rosters for the recovery code's key: the relay has others'
// pushes wait for a few seconds after, when RosterPull.Held says so, while the
// caller signs on top of what it read.
func (c *NetworkClient) RostersHeld(ctx context.Context, after uint64) (RosterPull, error) {
	var out RosterPull
	_, err := c.do(ctx, http.MethodGet, netRoster+"?hold=1&after="+strconv.FormatUint(after, 10), nil, &out)
	return out, err
}

// Removal asks the relay, which refuses this client's key, whether an
// admin took it off the roster: the answer is the roster versions that
// prove it, from before the last that lists it, for the kakel to check
// along its chain. A key the relay never knew, or one still let in, is
// refused.
func (c *NetworkClient) Removal(ctx context.Context) ([]network.SignedRoster, error) {
	var out RosterPull
	_, err := c.doMost(ctx, http.MethodGet, netRemoved, nil, &out, mostRemoval)
	return out.Rosters, err
}

// RemovalAfter is Removal for a kakel that holds roster version held, as one
// that waits to join holds its invite's: the proof begins after it, where the
// relay holds it, and there is no limit of a few versions back. One that only a
// version dropped since let in is sent that version too, and those it follows.
// A relay of an older release answers as Removal does.
func (c *NetworkClient) RemovalAfter(ctx context.Context, held uint64) ([]network.SignedRoster, error) {
	var out RosterPull
	_, err := c.doMost(ctx, http.MethodGet, netRemoved+"?after="+strconv.FormatUint(held, 10), nil, &out, mostRemoval)
	return out.Rosters, err
}

// mostRemoval is how large an answer to Removal is read: what mostProofFrom
// comes to, in JSON.
const mostRemoval = 4 << 20

// PushRosters pushes versions following p.Base, and a vouch, and returns
// the newest version the relay holds after. A refusal is a
// *NetRefusedError. The first push to a new relay carries, in p.Claim,
// the claim token the relay printed.
func (c *NetworkClient) PushRosters(ctx context.Context, p RosterPush) (uint64, error) {
	var out NetRefused
	_, err := c.do(ctx, http.MethodPut, netRoster, p, &out)
	return out.Newest, err
}

// Records fetches what changed after revision since (everything for 0).
func (c *NetworkClient) Records(ctx context.Context, since uint64) (RecordPull, error) {
	var out RecordPull
	_, err := c.do(ctx, http.MethodGet, netRecords+"?since="+strconv.FormatUint(since, 10), nil, &out)
	return out, err
}

// PushRecords pushes sealed records and heads, all or none. When the
// relay holds other revisions of some, the error is a *NetRefusedError
// whose Held are those copies.
func (c *NetworkClient) PushRecords(ctx context.Context, p RecordPush) error {
	_, err := c.do(ctx, http.MethodPost, netRecords, p, nil)
	return err
}

// OpenInvite opens an invite on the relay: the holder of the enrolment
// key whose public half is key may then come in until expires, to send
// its enrolment. Only an admin kakel opens one.
func (c *NetworkClient) OpenInvite(ctx context.Context, key ed25519.PublicKey, expires time.Time) error {
	_, err := c.do(ctx, http.MethodPut, netEnrol+"/"+network.DeviceID(key),
		InviteOpen{Key: key, Expires: expires.Unix()}, nil)
	return err
}

// SendEnrolment sends the sealed enrolment for the invite id, once: the
// client's key is the invite's enrolment key.
func (c *NetworkClient) SendEnrolment(ctx context.Context, id string, sealed []byte) error {
	_, err := c.do(ctx, http.MethodPost, netEnrol+"/"+url.PathEscape(id), sealed, nil)
	return err
}

// Enrolment is the sealed enrolment sent for the invite id, nil while
// none has been.
func (c *NetworkClient) Enrolment(ctx context.Context, id string) ([]byte, error) {
	var out []byte
	_, err := c.do(ctx, http.MethodGet, netEnrol+"/"+url.PathEscape(id), nil, &out)
	return out, err
}

// CloseInvite closes the invite id: its key is let in no more. Called with the
// invite's own key, it takes the enrolment back (InviteWithdrawn). A relay of
// an older kakel refuses that.
func (c *NetworkClient) CloseInvite(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, netEnrol+"/"+url.PathEscape(id), nil, nil)
	return err
}

// NetControl is a kakel's control socket on the network relay.
type NetControl struct {
	c      *NetworkClient
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
}

// Control opens the kakel's control socket. The relay says at once the
// roster version, the records' revision and who is online, and after
// that what changes, and knocks.
func (c *NetworkClient) Control(ctx context.Context) (*NetControl, error) {
	if err := c.setup(); err != nil {
		return nil, err
	}
	ws, err := c.dialer.open(ctx, c.wsTo(c.controlDoor()), nil)
	if err != nil {
		return nil, fmt.Errorf("hub %s: %w", c.where(), err)
	}
	ws.SetReadLimit(1 << 20)
	cctx, cancel := context.WithCancel(context.Background())
	go keepUp(cctx, ws, nil)
	return &NetControl{c: c, ws: ws, ctx: cctx, cancel: cancel}, nil
}

// controlDoor is the control socket's door, with what this kakel takes.
func (c *NetworkClient) controlDoor() string {
	door := netControl
	if c.Phones {
		door += "?phones=1&asks=1"
		if c.Page {
			door += "&page=1"
		}
		door += c.alsoSays
	}
	return door
}

// Next waits for the next event or knock.
func (n *NetControl) Next(ctx context.Context) (NetEvent, error) {
	_, b, err := n.ws.Read(ctx)
	if err != nil {
		return NetEvent{}, hubLost(ctx, err)
	}
	var e NetEvent
	if err := json.Unmarshal(b, &e); err != nil {
		return NetEvent{}, fmt.Errorf("the hub sent a garbled event: %w", err)
	}
	if e.Knock != "" && (e.Copies || e.Addr != "") {
		n.c.tickets.note(e.Knock)
	}
	return e, nil
}

// HubLostError says the control socket to a hub broke under it, with no word
// from the hub: it went off, stood down for another, or the way to it broke.
// In its own words, "failed to get reader: failed to read frame header: EOF",
// which says nothing to a person. Err is those words, for the log.
type HubLostError struct{ Err error }

func (e *HubLostError) Error() string {
	return "the connection to the hub broke, and it hasn't answered since: it may be off, or another computer may have taken its place"
}

func (e *HubLostError) Unwrap() error { return e.Err }

// hubLost is err, from reading the control socket, in words: one the hub
// closed with a word of its own, or ctx ending, is as it is.
func hubLost(ctx context.Context, err error) error {
	if ctx.Err() != nil || websocket.CloseStatus(err) != -1 || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return err
	}
	return &HubLostError{Err: err}
}

// Close closes the control socket.
func (n *NetControl) Close() error {
	n.cancel()
	return n.ws.CloseNow()
}

// wsTo is the WebSocket URL of a door.
func (c *NetworkClient) wsTo(door string) string { return "wss://" + c.Addr + "/" + door }

// Join opens a stream to the kakel device, through the relay: it is
// knocked on its control socket and brings the other end.
// A kakel that takes no stream is ErrJoinRefused.
func (c *NetworkClient) Join(ctx context.Context, device string) (net.Conn, error) {
	if err := c.setup(); err != nil {
		return nil, err
	}
	d, door := c.dialer, netJoin+"/"+url.PathEscape(device)
	if forCopies(ctx) {
		// The other kakel is told too, for its side of it.
		d, door = c.copies, door+"?copies=1"
	}
	ws, err := openAgain(ctx, d, c.wsTo(door))
	if err != nil {
		if err.Error() == joinRefused {
			err = refusedJoin{err}
		}
		return nil, fmt.Errorf("hub %s: %w", c.where(), err)
	}
	conn := stream(ws, linkAddr(device)).(*wsConn)
	conn.device, conn.names = device, c.Names
	return conn, nil
}

// openAgain opens the WebSocket at to with d, and once more when the
// connection to the hub it went on was given up for another as this
// computer moved to another network (ErrHubMoved): the first stream asked
// for after a move may have gone on the connection to where the hub was,
// and that is no reason to fail what the user asked for.
func openAgain(ctx context.Context, d Dialer, to string) (*websocket.Conn, error) {
	ws, err := d.open(ctx, to, nil)
	if errors.Is(err, ErrHubMoved) && ctx.Err() == nil {
		ws, err = d.open(ctx, to, nil)
	}
	return ws, err
}

// Accept brings the stream for the knock with ticket, from the kakel
// from.
func (c *NetworkClient) Accept(ctx context.Context, ticket, from string) (net.Conn, error) {
	if err := c.setup(); err != nil {
		return nil, err
	}
	d := c.dialer
	if c.tickets.take(ticket) {
		d = c.copies
	}
	ws, err := openAgain(ctx, d, c.wsTo(netAccept+"/"+url.PathEscape(ticket)))
	if err != nil {
		return nil, fmt.Errorf("hub %s: %w", c.where(), err)
	}
	return stream(ws, linkAddr(from)), nil
}

// Refuse tells the relay no stream is coming for the knock with ticket,
// so the kakel or phone that knocked hears at once, and why, as the
// relay says it to a phone and in its log; why may be "".
func (c *NetworkClient) Refuse(ctx context.Context, ticket, why string) error {
	c.tickets.take(ticket)
	var in any
	if why != "" {
		in = AcceptRefusal{Why: why}
	}
	_, err := c.do(ctx, http.MethodDelete, netAccept+"/"+url.PathEscape(ticket), in, nil)
	return err
}

// AnswerPorts answers the knock with ticket that asked at which ports this
// kakel offers what some addresses lead to (NetEvent.Ask): ports has those
// the phone may open now.
func (c *NetworkClient) AnswerPorts(ctx context.Context, ticket string, ports map[string]uint16) error {
	_, err := c.do(ctx, http.MethodDelete, netAccept+"/"+url.PathEscape(ticket), AcceptRefusal{Ports: ports}, nil)
	return err
}

// cutAtSignIn is a request the relay cut before it answered a byte, on
// a new connection whose TLS handshake passed on this end. The relay
// checks the client's certificate once the client has sent its last
// handshake message (TLS 1.3), so a key it turns away shows on the
// client's first read: as the bad certificate alert, or, when the relay
// shuts the connection while the request is still coming in, as a
// reset, a broken pipe or EOF, the alert lost. A relay that is down
// fails before that, in the dial or the handshake; a relay that dies
// between its handshake and its answer looks the same, but that is rare.
type cutAtSignIn struct{ err error }

func (e *cutAtSignIn) Error() string {
	return "the hub closed the connection before it answered: " + e.err.Error()
}

func (e *cutAtSignIn) Unwrap() error { return e.err }

// cutShort reports whether err is a connection cut by the other end: a
// reset, a broken pipe or EOF.
func cutShort(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || connResetOS(err)
}

// AnsweredStatus is the HTTP status that a network relay answered with, for an
// error of a NetworkClient that is such an answer, and 0 for any other.
func AnsweredStatus(err error) int {
	var ref *NetRefusedError
	if errors.As(err, &ref) {
		return ref.Status
	}
	var st *NetStatusError
	if errors.As(err, &st) {
		return st.Status
	}
	var a answered
	if errors.As(err, &a) {
		return a.status
	}
	return 0
}

// KeyRefused reports whether err is the network relay turning away the
// key the client signs in with: in the TLS handshake (a bad certificate
// alert, or the connection cut once the handshake passed, before the
// relay answered: see cutAtSignIn), or with 403. A relay that can't be
// reached, or one whose pin doesn't match, is not that.
func KeyRefused(err error) bool {
	var cut *cutAtSignIn
	if errors.As(err, &cut) {
		return true
	}
	var ref *NetRefusedError
	if errors.As(err, &ref) {
		return ref.Status == http.StatusForbidden
	}
	var a answered
	if errors.As(err, &a) {
		return a.status == http.StatusForbidden
	}
	var oe *net.OpError
	return errors.As(err, &oe) && oe.Op == "remote error" && oe.Err != nil && oe.Err.Error() == "tls: bad certificate"
}
