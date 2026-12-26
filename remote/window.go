package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/serve"
)

// Reach is everything reaching another kakel window needs.
type Reach struct {
	// Addr is where the window serves, which its host key is kept
	// under, and KeyFile the key to offer it.
	Addr, KeyFile string
	// Through makes the connection the window is reached over, in place
	// of a TCP connection to Addr: a stream through a relay, or through
	// a jump server. A nil one dials Addr from this machine.
	Through func(ctx context.Context) (net.Conn, error)
	// Shown is what to call the window, when Addr is not it.
	Shown string
	Ring  *Ring
	Ask   Ask

	// Known says where the windows already reached are recorded. Given
	// rather than looked up, so a test can hand over a file of its own.
	Known func() (string, error)

	// Agent is where the keys an SSH agent holds come from: the socket to
	// hold until signing is done, and the agent speaking over it. A nil
	// one asks the agent running on this machine.
	//
	// Listing is left to the ladder to call, so the same bound and the
	// same "it did not answer" applies here as anywhere else.
	Agent func() (io.Closer, agent.Agent, error)

	// Saying is told what is being done now, for the row to show. It is
	// called from the goroutine doing it, so it hands the work to
	// whatever draws. A nil one is not called.
	Saying func(what string)

	// Wrong is told the steps that did not go well, which a window draws
	// differently from the ones that did. A nil one sends them to
	// Saying instead.
	Wrong func(what string)

	// Patience is how long the other end has to get through the
	// handshake. Zero asks the serve package for its own.
	Patience time.Duration

	// Link, when set, signs in to the share named Share by a one-time
	// link: with the key the link makes and nothing else, the window
	// checked by the link itself rather than known_hosts, as the link
	// names the window that made it.
	Link  *serve.LinkSecret
	Share string
	// Name and About are who this kakel says it is, after signing in by
	// Link, to a share that waits to hear it before it asks the user:
	// the name the user goes by, and this kakel's build and system.
	Name, About string

	// Back, when set, comes back to this kakel's seat in a share first,
	// as serve.BackTo(Back.Share) with Back.Key. Where the seat is gone,
	// forgotten or ended, it signs in as it would without Back, unless
	// Back.Again says this joins that share again: see BackSeat.
	Back *BackSeat
	// PassedOver, when set, hears that the seat Back names was gone,
	// and that this signs in as it would without Back.
	PassedOver func()

	// Own, when set, is a key of kakel's own, offered after the user's
	// keys, for a window that lets in any key, as a share's code does:
	// a user with no SSH key signs in with it. It is asked for only when
	// its turn comes, so a user whose key signs in never makes one.
	Own func() (ssh.Signer, error)

	// Device, when set, reaches a kakel of the user's own network: it
	// signs in with this kakel's device key and nothing else, and the
	// other must show the host key the roster pins for it. Nothing is
	// asked and known_hosts is not read.
	Device *DeviceSignIn

	// Claim, when set, is a one-time claim, given as a password after a key a kakel with no key let in yet accepts:
	// that kakel keeps the key, and lets it in from then on.
	Claim string
}

// BackSeat is how a kakel comes back to its seat in a share: the share,
// and a key the seat knows, as one handed over with serve.Window.Keep.
type BackSeat struct {
	Share string
	Key   ssh.Signer
	// HostKey checks the window, as a one-time link's secret does. A nil
	// one checks it against the windows already reached.
	HostKey ssh.HostKeyCallback
	// Only says the seat is the only way back in: it was given by a
	// one-time link, which lets in once.
	Only bool
	// Again says this joins the share again, by Join Again or
	// Reconnect, rather than reaching the same address some other way.
	// Joining again, a seat that is gone is said so: ErrSeatGone where
	// Only says there is no other way in, and why the host ended it
	// where it did. Otherwise, as for Connect to the host's remote
	// access, a seat that is gone is passed over.
	Again bool
}

// DeviceSignIn is how a kakel signs in to another of its network.
type DeviceSignIn struct {
	// Key is this kakel's device key.
	Key ssh.Signer
	// HostKey is the network host key the roster lists for the other.
	HostKey ssh.PublicKey
	// Direct are the addresses on the LAN the other said it listens on,
	// as host:port. Each is tried straight away, and the stream Through
	// gives after HeadStart; the first to sign in wins, and the others
	// are closed. An address is only a hint: the host key decides, and
	// one that answers with another key is dropped and said to Wrong.
	Direct []string
	// HeadStart is how long the LAN has before the relay is tried too.
	// Zero is DirectHeadStart.
	HeadStart time.Duration
	// Went, when set, hears the way that won: the LAN address, or ""
	// for Through.
	Went func(direct string)
}

// DirectHeadStart is how long the LAN addresses of a kakel are tried
// before its relay is tried too.
const DirectHeadStart = 250 * time.Millisecond

// DirectAgain is how long after a LAN address of a kakel failed it is
// tried again, while the relay is still trying.
var DirectAgain = 500 * time.Millisecond

// ErrWrongHostKey says a kakel of the network showed a host key the
// roster does not list for it.
var ErrWrongHostKey = errors.New("it showed a host key the network's roster does not list for it: something stands between the two kakels, or the roster here is old")

// check is the host key check for the kakel the roster pins.
func (d *DeviceSignIn) check(_ string, _ net.Addr, key ssh.PublicKey) error {
	if d.HostKey == nil || string(key.Marshal()) != string(d.HostKey.Marshal()) {
		return ErrWrongHostKey
	}
	return nil
}

// ErrSeatGone says the seat a one-time link gave is gone, and the link
// lets nobody in again.
var ErrSeatGone = errors.New("the place the one-time link gave you in the share has gone, and the link lets in only once. Ask for a new link")

// refused reports whether err is the other window turning the keys
// offered away.
func refused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unable to authenticate")
}

// Refused reports whether err is the other end turning the keys offered away.
func Refused(err error) bool { return refused(err) }

// say tells the row what is being done now.
func (r Reach) say(what string) {
	if r.Saying != nil {
		r.Saying(what)
	}
}

// stepKeys, stepConnect, stepGivingUp and stepConnected are what a
// connection says it is doing, in the order it does them.
const (
	stepKeys      = "finding a key to offer"
	stepConnect   = "connecting"
	stepGivingUp  = "giving up"
	stepConnected = "connected"
)

// ReachWindow does the part that must not run on the goroutine that
// draws: reading the disk, unlocking a key, and the handshake itself.
func ReachWindow(ctx context.Context, r Reach) (*serve.Window, error) {
	type answer struct {
		win *serve.Window
		err error
	}
	back := make(chan answer, 1)
	go func() {
		win, err := r.reach(ctx)
		back <- answer{win: win, err: err}
	}()
	select {
	case got := <-back:
		return got.win, got.err
	case <-ctx.Done():
		r.say(stepGivingUp)
		// Given up on. Every step of reaching a window is bounded, so
		// the one still running ends on its own; it is waited for here
		// rather than abandoned, because it may yet come back holding a
		// connection that nothing else would close.
		go func() {
			if got := <-back; got.win != nil {
				_ = got.win.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// reach makes the connection, step by step. It runs on a goroutine of
// ReachWindow's, which is what lets giving up be answered at once
// however far this has got.
func (r Reach) reach(ctx context.Context) (win *serve.Window, err error) {
	known, err := r.Known()
	if err != nil {
		return nil, err
	}
	// A dialog the user dismisses gives up on the take-over rather than
	// being treated as one more key that did not work.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ask := newCancelAsk(r.Ask, cancel)
	r.Ask = ask.asker()
	if r.Back != nil {
		win, err := r.reachBack(ctx, known)
		// Ended by the host, which says why, or forgotten, which it
		// does not.
		var ended *serve.GoneError
		isEnded := errors.As(err, &ended)
		switch {
		case err == nil:
			return win, nil
		case !refused(err) && !isEnded:
			if why := ask.reason(); why != nil {
				return nil, why
			}
			return nil, err
		case r.Back.Again && r.Back.Only:
			return nil, ErrSeatGone
		case r.Back.Again && isEnded:
			return nil, err
		}
		// The seat is gone: in as at first.
		r.say("the seat in the share has gone, signing in again")
		if r.PassedOver != nil {
			r.PassedOver()
		}
	}
	if r.Link != nil {
		return r.reachByLink(ctx)
	}
	if r.Device != nil {
		return r.reachDevice(ctx)
	}

	r.say(stepKeys)
	a, err := r.climb(ctx)
	if err != nil {
		return nil, err
	}
	// Held open until the handshake is done. A signer the agent holds
	// signs over that socket, so closing it first leaves a key that can
	// be offered and cannot be used -- and one such key fails the whole
	// handshake, with the others never tried.
	defer func() {
		a.done()
		if closer := a.agentCloser(); closer != nil {
			// A socket to the agent that will not close is worth saying
			// out loud: it is one of eight the agent will hold, and
			// nothing else here would ever mention it.
			err = errors.Join(err, closer.Close())
		}
	}()
	if len(a.ladder) == 0 {
		return nil, noKeysToOffer(a.agentTrouble())
	}

	asking := r.Ask
	if r.Shown != "" {
		asking = shownAsk{Ask: r.Ask, shown: r.Shown}
	}
	check, err := hostKeyCheck(ctx, []string{known}, asking)
	if err != nil {
		return nil, err
	}
	r.say(stepConnect)
	win, err = serve.Dial(ctx, serve.DialConfig{
		Addr: r.Addr, Reach: r.Through, Shown: r.Shown, Auth: a.next, HostKey: check, Patience: r.Patience,
		Saying: r.Saying,
	})
	if err != nil {
		// What the user said, when they said anything: "the dialog was
		// cancelled" beats x/crypto reporting that no method remained.
		if why := ask.reason(); why != nil {
			return nil, why
		}
		// A key that could not be offered, joined onto what the other
		// end said. Taking a window over offers keys and nothing else,
		// so a passphrase that did not unlock one is most of the reason
		// there was nothing left to try.
		if why := a.keyTrouble(); why != nil {
			return nil, errors.Join(why, err)
		}
		return nil, err
	}
	r.say(stepConnected)
	return win, nil
}

// reachByLink signs in by a one-time link: its own key, its own check of
// the window.
func (r Reach) reachByLink(ctx context.Context) (*serve.Window, error) {
	key, err := r.Link.Key()
	if err != nil {
		return nil, err
	}
	r.say(stepConnect)
	win, err := serve.Dial(ctx, serve.DialConfig{
		Addr: r.Addr, Reach: r.Through, Shown: r.Shown, User: serve.ShareUser(r.Share), Keys: []ssh.Signer{key},
		HostKey: r.Link.HostKeyCallback(), Patience: r.Patience, Saying: r.Saying,
	})
	if err != nil {
		return nil, err
	}
	if r.Name != "" {
		// A share that does not wait for a name takes this as said
		// already, and a kakel too old to hear it never waits for one:
		// either way, what comes of it is not this sign-in's to fail.
		if err := win.Join(r.Name, r.About); err != nil {
			r.say("the share was not told who this is: " + err.Error())
		}
	}
	r.say(stepConnected)
	return win, nil
}

// reachDevice signs in to a kakel of the network: the device key, and
// the host key the roster pins. With LAN addresses to try, it races
// them against the relay (see DeviceSignIn.Direct).
func (r Reach) reachDevice(ctx context.Context) (*serve.Window, error) {
	if r.Device.Key == nil {
		return nil, errors.New("remote: no device key to sign in with")
	}
	r.say(stepConnect)
	var win *serve.Window
	var err error
	direct := ""
	if len(r.Device.Direct) == 0 {
		win, err = r.dialDevice(ctx, "", r.Saying)
	} else {
		win, direct, err = r.raceDevice(ctx)
	}
	if err != nil {
		return nil, err
	}
	if r.Device.Went != nil {
		r.Device.Went(direct)
	}
	r.say(stepConnected)
	return win, nil
}

// dialDevice signs in to a kakel of the network over one way: straight
// to the LAN address direct, or through Through when direct is "".
func (r Reach) dialDevice(ctx context.Context, direct string, saying func(string)) (*serve.Window, error) {
	cfg := serve.DialConfig{
		Addr: r.Addr, Reach: r.Through, Shown: r.Shown, Keys: []ssh.Signer{r.Device.Key},
		HostKey: r.Device.check, Patience: r.Patience, Saying: saying,
	}
	if direct != "" {
		cfg.Addr, cfg.Reach = direct, nil
	}
	return serve.Dial(ctx, cfg)
}

// raceDevice tries each LAN address at once, and the relay after the
// LAN's head start, or as soon as every LAN address has failed. A LAN
// address that fails is tried again every DirectAgain while the relay
// is still trying: a kakel starting again listens on the LAN at once,
// but is back on the relay only seconds later, and the relay, which
// waits for it, would win and keep the connection on the relay. The
// first to sign in wins; the rest are given up on, and any that signs
// in after is closed. It returns the window and the LAN address that
// won, "" for the relay.
func (r Reach) raceDevice(ctx context.Context) (*serve.Window, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type tried struct {
		win    *serve.Window
		direct string
		err    error
	}
	back := make(chan tried, len(r.Device.Direct)+1)
	try := func(direct, label string) {
		saying := func(what string) { r.say(label + ": " + what) }
		if label == "" {
			// Tried again: said once already.
			saying = nil
		}
		go func() {
			win, err := r.dialDevice(ctx, direct, saying)
			back <- tried{win: win, direct: direct, err: err}
		}()
	}
	for _, addr := range r.Device.Direct {
		try(addr, "on the LAN at "+addr)
	}
	head := r.Device.HeadStart
	if head <= 0 {
		head = DirectHeadStart
	}
	timer := time.NewTimer(head)
	defer timer.Stop()
	relayOn := false
	startRelay := func() {
		if !relayOn && r.Through != nil {
			relayOn = true
			try("", "through the relay")
		}
	}
	running := len(r.Device.Direct)
	// again hears a LAN address to try again; waiting are those to come.
	again := make(chan string, len(r.Device.Direct))
	waiting := 0
	relayDone := false
	var lanErr, relayErr error
	for running > 0 || waiting > 0 || !relayOn && r.Through != nil {
		select {
		case addr := <-again:
			waiting--
			if !relayDone {
				running++
				try(addr, "")
			}
		case <-timer.C:
			startRelay()
			if relayOn {
				running++
			}
		case got := <-back:
			running--
			if got.err == nil {
				// The rest are given up on: one that signs in all the same
				// is closed, as nothing else would.
				cancel()
				go func(left int) {
					for ; left > 0; left-- {
						if late := <-back; late.win != nil {
							_ = late.win.Close()
						}
					}
				}(running)
				return got.win, got.direct, nil
			}
			if got.direct == "" {
				relayErr, relayDone = got.err, true
				continue
			}
			if errors.Is(got.err, ErrWrongHostKey) {
				// A hint, and a wrong one: something else answers at that
				// address. It is dropped, and said so.
				r.wrong("the kakel's LAN address " + got.direct + " answered with another host key: dropped")
			} else if r.Through != nil && !relayDone {
				// Not listening yet, maybe: tried again while the relay
				// still tries.
				waiting++
				addr := got.direct
				time.AfterFunc(DirectAgain, func() {
					select {
					case again <- addr:
					case <-ctx.Done():
					}
				})
			}
			lanErr = errors.Join(lanErr, got.err)
			if running == 0 && !relayOn {
				// Every LAN address failed: the relay need not wait.
				timer.Stop()
				startRelay()
				if relayOn {
					running++
				}
			}
		case <-ctx.Done():
			// The tries end with ctx; the window ReachWindow waits for
			// never comes.
			go func(left int) {
				for ; left > 0; left-- {
					if late := <-back; late.win != nil {
						_ = late.win.Close()
					}
				}
			}(running)
			return nil, "", ctx.Err()
		}
	}
	if relayErr != nil {
		return nil, "", relayErr
	}
	return nil, "", lanErr
}

// wrong says a step that did not go well.
func (r Reach) wrong(what string) {
	if r.Wrong != nil {
		r.Wrong(what)
		return
	}
	r.say(what)
}

// reachBack comes back to this kakel's seat in a share, with the key the
// seat knows and nothing else.
func (r Reach) reachBack(ctx context.Context, known string) (*serve.Window, error) {
	check := r.Back.HostKey
	if check == nil {
		asking := r.Ask
		if r.Shown != "" {
			asking = shownAsk{Ask: r.Ask, shown: r.Shown}
		}
		var err error
		if check, err = hostKeyCheck(ctx, []string{known}, asking); err != nil {
			return nil, err
		}
	}
	r.say(stepConnect)
	win, err := serve.Dial(ctx, serve.DialConfig{
		Addr: r.Addr, Reach: r.Through, Shown: r.Shown, User: serve.BackTo(r.Back.Share), Keys: []ssh.Signer{r.Back.Key},
		HostKey: check, Patience: r.Patience, Saying: r.Saying,
	})
	if err != nil {
		return nil, err
	}
	r.say(stepConnected)
	return win, nil
}

// ladder is what a take-over offers: keys and nothing else, because the
// other end accepts nothing else.
//
// A key file named is the only key offered, and the SSH agent is left
// shut: naming one is the user saying which key this address may see.
func (r Reach) ladder(ctx context.Context) (*auth, error) {
	cfg := Config{Ring: r.Ring, Ask: r.Ask, Saying: r.Saying, Wrong: r.Wrong,
		KeysOnly: true, agent: r.Agent}
	if r.KeyFile != "" {
		cfg.Identities = []string{r.KeyFile}
		cfg.NoAgent, cfg.NoRing = true, true
	}
	return authMethods(ctx, cfg)
}

// climb is the ladder with kakel's own key and the one-time claim after the user's keys.
func (r Reach) climb(ctx context.Context) (*auth, error) {
	a, err := r.ladder(ctx)
	if err != nil {
		return nil, err
	}
	if r.Own != nil {
		a.ladder = append(a.ladder, ownRung(a, r.Own, r.Saying))
	}
	if r.Claim != "" {
		a.ladder = append(a.ladder, claimRung(r.Claim))
	}
	return a, nil
}

// ownRung offers kakel's own key, from own, last, and only when none of
// the user's own keys was offered: a share that sent a guest away bars
// the keys they came with, and kakel's own key must not let them back.
// An agent with no keys offers none, so a user with nothing but that
// still gets kakel's own. A key that cannot be had is kept as a, the
// other keys' trouble is, to be said with what the other end says.
func ownRung(a *auth, own func() (ssh.Signer, error), saying func(string)) rung {
	return rung{method: methodPublicKey, what: "kakel's own key", build: func() ssh.AuthMethod {
		return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			if a.offeredTheirs() {
				saySo(saying, "kakel's own key is not offered: your own keys were")
				return nil, nil
			}
			signer, err := own()
			if err != nil {
				err = fmt.Errorf("remote: kakel's own key: %w", err)
				a.keyFailed(err)
				return nil, err
			}
			saySo(saying, "offering kakel's own key")
			return []ssh.Signer{signer}, nil
		})
	}}
}

// shownAsk asks about a host key under the name the window is shown by,
// rather than the one its key is kept under.
type shownAsk struct {
	Ask
	shown string
}

func (s shownAsk) TrustHostKey(ctx context.Context, k HostKey) (bool, error) {
	k.Shown = s.shown
	return s.Ask.TrustHostKey(ctx, k)
}

// claimRung gives the one-time claim as a password, which a kakel asks for only after it accepted a key.
func claimRung(claim string) rung {
	return rung{method: methodPassword, what: "the one-time code", build: func() ssh.AuthMethod { return ssh.Password(claim) }}
}
