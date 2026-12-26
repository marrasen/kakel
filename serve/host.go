package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/session"
)

// The biggest pane a client may ask for. A size is four bytes on the
// wire and arrives from the other end, so it is clamped here rather
// than trusted: the machine that sent it is not the one that has to
// make a terminal that size.
const mostCells = 10000

// How many streams one connection may have carried at once, for its
// tunnels: each is a socket on this machine or a channel on a connection
// it holds, and a client must not be able to use them all up.
const mostStreams = 256

// dialWait is how long a stream's far end has to answer.
const dialWait = 15 * time.Second

// How many logs one connection may be reading at once: each is a
// reader following a log here, and a client must not be able to open
// them without end.
const mostLogs = 16

// How many file sessions one connection may have at once.
//
// A file session is not a channel and a buffer: an SFTP server is a
// dozen goroutines and as many open files as it is asked for, none of
// which shows anywhere in the window being served. A browser uses one
// per pane, so this is far more than anybody opens and little enough
// that a client cannot quietly make this machine run out of handles.
//
// It counts the sessions being served right now. A relay left parked on a
// machine that stopped answering has already ended its session and is not
// counted, so this is no bound on those.
const mostFileSessions = 16

// serveChannels answers what a client opens on its connection.
//
// Everything but a session is refused by name, so an ordinary SSH
// client that finds this port is told what is wrong rather than handed
// a shell it did not ask for.
//
// ctx ends when the connection has finished. It returns once every
// session it started has been hung up on.
func (s *Server) serveChannels(ctx context.Context, c *Client, chans <-chan ssh.NewChannel) {
	var running sync.WaitGroup
	// Counted rather than held in a list: nothing needs to name them,
	// only to know how many there are. Written by the goroutines that
	// finish and read by this one.
	var files, streams, logs, screens atomic.Int32
	for nch := range chans {
		if c.offers {
			_ = nch.Reject(ssh.Prohibited, onlyOffers)
			continue
		}
		if c.borrow && nch.ChannelType() != chanLend {
			_ = nch.Reject(ssh.Prohibited, onlyBorrows)
			continue
		}
		if phoneMayNot(c) && (nch.ChannelType() == chanLend || nch.ChannelType() == chanPort) {
			_ = nch.Reject(ssh.Prohibited, phoneOnly)
			continue
		}
		if !s.mayOpen(c) {
			_ = nch.Reject(ssh.ResourceShortage, "that is more than this kakel opens for one guest")
			continue
		}
		if sc := c.scopeOf(); sc != nil && !scopeLets(sc, nch) {
			// One gate for everything a scoped client may not open: new
			// shells, tunnels, files, logs, the clipboard, and any pane
			// outside its scope, even asked for by ID. What it does not
			// name is refused, so a channel added later is closed to it
			// until opened on purpose.
			_ = nch.Reject(ssh.Prohibited, notShared)
			continue
		}
		if nch.ChannelType() == chanDirect {
			addr, ok := directTarget(nch.ExtraData())
			if !ok {
				_ = nch.Reject(ssh.ConnectionFailed, "that is not a direct-tcpip request")
				continue
			}
			if streams.Load() >= mostStreams {
				_ = nch.Reject(ssh.ResourceShortage,
					"this kakel is already carrying as many streams as it will on one connection")
				continue
			}
			streams.Add(1)
			running.Go(func() {
				defer streams.Add(-1)
				s.runDirect(ctx, nch, c, addr)
			})
			continue
		}
		if nch.ChannelType() == chanDial {
			var want dialOn
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not a stream request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			if streams.Load() >= mostStreams {
				_ = nch.Reject(ssh.ResourceShortage,
					"this kakel is already carrying as many streams as it will on one connection")
				continue
			}
			streams.Add(1)
			running.Go(func() {
				defer streams.Add(-1)
				s.runDial(ctx, nch, want)
			})
			continue
		}
		if nch.ChannelType() == chanPort {
			var want portOn
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil || want.Name == "" || len(want.Name) > mostID ||
				len(want.Target) > mostID {
				_ = nch.Reject(ssh.ConnectionFailed, "that is not a port this kakel understands")
				continue
			}
			if streams.Load() >= mostStreams {
				_ = nch.Reject(ssh.ResourceShortage,
					"this kakel is already carrying as many streams as it will on one connection")
				continue
			}
			streams.Add(1)
			running.Go(func() {
				defer streams.Add(-1)
				s.runPort(ctx, nch, c, want)
			})
			continue
		}
		if nch.ChannelType() == chanLend {
			if streams.Load() >= mostStreams {
				_ = nch.Reject(ssh.ResourceShortage,
					"this kakel is already carrying as many streams as it will on one connection")
				continue
			}
			streams.Add(1)
			running.Go(func() {
				defer streams.Add(-1)
				s.runLend(ctx, nch, c)
			})
			continue
		}
		if nch.ChannelType() == chanControl {
			ch, reqs, err := nch.Accept()
			if err != nil {
				s.onError(fmt.Errorf("serve: take a watcher: %w", err))
				continue
			}
			running.Go(func() {
				s.runControl(ctx, c, ch, reqs)
			})
			continue
		}
		if nch.ChannelType() == chanScreens {
			var want openScreens
			switch {
			case ssh.Unmarshal(nch.ExtraData(), &want) != nil || want.ID == "" || len(want.ID) > mostID:
				_ = nch.Reject(ssh.ConnectionFailed, "that is not a pane")
			case s.cfg.Screens == nil:
				_ = nch.Reject(ssh.Prohibited, "this kakel does not show its panes as screens")
			case screens.Load() >= mostScreens:
				_ = nch.Reject(ssh.ResourceShortage, "this kakel already shows as many panes as it will on one connection")
			default:
				screens.Add(1)
				running.Go(func() {
					defer screens.Add(-1)
					s.runScreens(ctx, c, nch, want.ID)
				})
			}
			continue
		}
		if nch.ChannelType() == chanClipboard {
			running.Go(func() { s.runClipboard(ctx, nch) })
			continue
		}
		if nch.ChannelType() == chanFiles {
			var want openFiles
			// No payload asks for the machine being served, which is
			// what a client of an older build sends.
			if len(nch.ExtraData()) > 0 {
				if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
					// The same shape trouble a session request has: the
					// encoding is positional, so this is a kakel of
					// another build.
					_ = nch.Reject(ssh.ConnectionFailed,
						"that is not a file session request this kakel understands: "+
							"both kakels have to be the same build")
					continue
				}
			}
			if files.Load() >= mostFileSessions {
				_ = nch.Reject(ssh.ResourceShortage,
					"this kakel already has as many file sessions open"+
						" as it will on one connection")
				continue
			}
			files.Add(1)
			if c.scopeOf() != nil {
				// Held to its folders, and to nothing else of this
				// machine: the gate let it through for those alone.
				running.Go(func() {
					defer files.Add(-1)
					s.runJail(ctx, nch, c)
				})
				continue
			}
			running.Go(func() {
				defer files.Add(-1)
				s.runFiles(ctx, nch, want.Host)
			})
			continue
		}
		if nch.ChannelType() == chanLog {
			var want logOf
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not a log request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			if s.cfg.Log == nil {
				_ = nch.Reject(ssh.Prohibited, "this kakel does not show the logs of the machines it reaches")
				continue
			}
			if logs.Load() >= mostLogs {
				_ = nch.Reject(ssh.ResourceShortage, "this kakel is already showing as many logs as it will on one connection")
				continue
			}
			logs.Add(1)
			running.Go(func() {
				defer logs.Add(-1)
				s.runLog(ctx, nch, want)
			})
			continue
		}
		if nch.ChannelType() == SessionOnChannel {
			var want openOn
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not a session request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			ch, reqs, err := nch.Accept()
			if err != nil {
				s.onError(fmt.Errorf("serve: take a session: %w", err))
				continue
			}
			running.Go(func() {
				s.runSession(ctx, c, "", ch, reqs, want.Cols, want.Rows, false, func(cols, rows int) (session.Session, Attached, error) {
					if s.cfg.OpenOn == nil {
						return nil, Attached{}, errors.New("this kakel cannot open anything on the machines it reaches")
					}
					return s.opensFor(c).OpenOn(want.Host, want.Command, want.Dir, cols, rows)
				})
			})
			continue
		}
		if nch.ChannelType() == SessionInChannel {
			var want openOn
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not a session request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			if s.cfg.OpenIn == nil {
				// As a window of an older build refuses it, so the client
				// opens it the way it would there.
				_ = nch.Reject(ssh.UnknownChannelType, "this kakel does not open panes in a folder")
				continue
			}
			running.Go(func() { s.runSessionIn(ctx, c, nch, want) })
			continue
		}
		if nch.ChannelType() == SessionWindowChannel {
			var want openInWindow
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil || len(want.Beside) > mostID {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not a session request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			if s.cfg.OpenInWindow == nil {
				_ = nch.Reject(ssh.UnknownChannelType, "this kakel does not open terminals in its windows for others")
				continue
			}
			if !c.ownsAll() {
				_ = nch.Reject(ssh.Prohibited, "only a kakel with a key let in to the whole of this one opens terminals in its windows")
				continue
			}
			ch, reqs, err := nch.Accept()
			if err != nil {
				s.onError(fmt.Errorf("serve: take a session: %w", err))
				continue
			}
			running.Go(func() {
				s.runSession(ctx, c, "", ch, reqs, want.Cols, want.Rows, false, func(cols, rows int) (session.Session, Attached, error) {
					return s.opensFor(c).OpenInWindow(int(want.Window), want.Beside, cols, rows)
				})
			})
			continue
		}
		if nch.ChannelType() == AttachInChannel {
			var want openSession
			if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil || want.Attach == "" {
				_ = nch.Reject(ssh.ConnectionFailed,
					"that is not an attach request this kakel understands: "+
						"both kakels have to be the same build")
				continue
			}
			running.Go(func() { s.runAttachIn(ctx, c, nch, want) })
			continue
		}
		if nch.ChannelType() != SessionChannel {
			why := "this is kakel, and it serves " + SessionChannel
			if nch.ChannelType() == "session" {
				// Plain ssh asking for a shell, as it does without -N.
				// The name stays first: a kakel connecting to this
				// port as a server knows a window by it.
				why += "; plain ssh gets tunnels and no shell, so give ssh -N with -L, or use -J or -W"
			}
			_ = nch.Reject(ssh.UnknownChannelType, why)
			continue
		}
		var want openSession
		if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
			// The shape is fixed and positional, with no room for a
			// field one end knows and the other does not, so this is
			// what a kakel of another build looks like from here.
			_ = nch.Reject(ssh.ConnectionFailed,
				"that is not a session request this kakel understands: "+
					"both kakels have to be the same build")
			continue
		}
		ch, reqs, err := nch.Accept()
		if err != nil {
			// The connection has gone. Whatever is left in chans goes
			// with it, so there is nothing to do but say so.
			s.onError(fmt.Errorf("serve: take a session: %w", err))
			continue
		}
		running.Go(func() {
			s.runSession(ctx, c, want.Attach, ch, reqs, want.Cols, want.Rows, false, s.starter(c, want))
		})
	}
	// The connection is finished. Waiting here is what keeps the window
	// from saying the client has gone while a shell it started is still
	// being hung up on.
	running.Wait()
}

// runSessionIn opens what a client asked for over SessionInChannel, and
// carries it, or refuses the channel with why it could not be opened,
// for the client to say where it waits for it. It is opened before the
// channel is taken, so the size asked for is clamped here as runSession
// clamps it.
func (s *Server) runSessionIn(ctx context.Context, c *Client, nch ssh.NewChannel, want openOn) {
	cols := min(max(int(want.Cols), 1), mostCells)
	rows := min(max(int(want.Rows), 1), mostCells)
	sess, named, err := s.opensFor(c).OpenIn(want.Host, want.Command, want.Dir, cols, rows)
	if err != nil {
		why := ssh.ConnectionFailed
		if errors.Is(err, ErrNoFolder) {
			why = rejectNoFolder
		}
		_ = nch.Reject(why, err.Error())
		s.onError(fmt.Errorf("serve: open a session: %w", err))
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		// The client has gone: what was opened for it goes too.
		_ = sess.Close()
		if s.cfg.CloseOpened != nil && named.ID != "" {
			_ = s.cfg.CloseOpened(named)
		}
		s.onError(fmt.Errorf("serve: take a session: %w", err))
		return
	}
	// Taking the channel can work after the client has gone, as the
	// answer can still be written before this end hears the connection
	// close: runSession asks the client to say it has the channel.
	s.runSession(ctx, c, "", ch, reqs, want.Cols, want.Rows, true, func(int, int) (session.Session, Attached, error) {
		return sess, named, nil
	})
}

// runAttachIn attaches to what a client named over AttachInChannel, and
// carries it, or refuses the channel with why it could not: the session
// is made before the channel is taken.
func (s *Server) runAttachIn(ctx context.Context, c *Client, nch ssh.NewChannel, want openSession) {
	cols := min(max(int(want.Cols), 1), mostCells)
	rows := min(max(int(want.Rows), 1), mostCells)
	sess, _, err := s.starter(c, want)(cols, rows)
	if err != nil {
		why := ssh.ConnectionFailed
		if errors.Is(err, ErrNotOpen) {
			why = rejectNotOpen
		}
		_ = nch.Reject(why, err.Error())
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		_ = sess.Close()
		s.onError(fmt.Errorf("serve: take a session: %w", err))
		return
	}
	s.runSession(ctx, c, want.Attach, ch, reqs, want.Cols, want.Rows, false, func(int, int) (session.Session, Attached, error) {
		return sess, Attached{}, nil
	})
}

// goneWait is how long after a channel goes unanswered its connection is
// waited on to end, to tell a client gone from one that closed it.
const goneWait = 2 * time.Second

// connectionGone reports whether the connection ctx follows ends within
// goneWait.
func connectionGone(ctx context.Context) bool {
	t := time.NewTimer(goneWait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-t.C:
		return false
	}
}

// runLog gives a client a machine's log to read, or refuses the channel
// saying why: a log that ended at once would leave the client a pane
// that closed before anybody read it.
func (s *Server) runLog(ctx context.Context, nch ssh.NewChannel, want logOf) {
	sess, err := s.cfg.Log(want.Host)
	if err != nil {
		_ = nch.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		_ = sess.Close()
		s.onError(fmt.Errorf("serve: take a log: %w", err))
		return
	}
	s.runSession(ctx, nil, "", ch, reqs, 80, 24, false, func(int, int) (session.Session, Attached, error) {
		return sess, Attached{}, nil
	})
}

// runDial dials what a client asked for and carries the stream until
// one end or the other closes it, or the client's connection goes.
func (s *Server) runDial(ctx context.Context, nch ssh.NewChannel, want dialOn) {
	if s.cfg.Dial == nil {
		_ = nch.Reject(ssh.Prohibited, "this kakel does not carry tunnels to the machines it reaches")
		return
	}
	s.carry(ctx, nch, dialWait, func(ctx context.Context) (net.Conn, error) { return s.cfg.Dial(ctx, want.Host, want.Addr) })
}

// runPort dials the port the client asks for, as this kakel offers it
// to its network, and carries it.
func (s *Server) runPort(ctx context.Context, nch ssh.NewChannel, c *Client, want portOn) {
	if s.cfg.Port == nil {
		_ = nch.Reject(ssh.Prohibited, "this kakel offers no ports")
		return
	}
	s.carry(ctx, nch, dialWait, func(ctx context.Context) (net.Conn, error) { return s.cfg.Port(ctx, c, want.Name, want.Target) })
}

// runDirect dials a plain SSH client's tunnel, from the machine its
// user name names, and carries it.
func (s *Server) runDirect(ctx context.Context, nch ssh.NewChannel, c *Client, addr string) {
	if s.cfg.DialAs == nil {
		_ = nch.Reject(ssh.Prohibited, "this kakel does not carry tunnels")
		return
	}
	// Longer than a kakel window's: the machine named may have to be
	// connected to first.
	s.carry(ctx, nch, connectWait, func(ctx context.Context) (net.Conn, error) { return s.cfg.DialAs(ctx, c, addr) })
}

// connectWait is how long a plain SSH client's stream has to open,
// connecting to the machine it goes out from on the way.
const connectWait = time.Minute

// carry dials with dial, given within to answer, and carries the stream
// on nch until one end or the other closes it, or the client's
// connection goes.
func (s *Server) carry(ctx context.Context, nch ssh.NewChannel, within time.Duration,
	dial func(ctx context.Context) (net.Conn, error)) {
	dctx, cancel := context.WithTimeout(ctx, within)
	far, err := dial(dctx)
	cancel()
	if err != nil {
		// Said to the client, whose tunnel reports it on its own row.
		_ = nch.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		_ = far.Close()
		s.onError(fmt.Errorf("serve: take a stream: %w", err))
		return
	}
	var once sync.Once
	both := func() {
		once.Do(func() {
			_ = ch.Close()
			_ = far.Close()
		})
	}
	// The requests end only when the client has closed the channel
	// both ways, which reads as no more than the end of what it sends:
	// then the far end goes too, rather than being waited on for an
	// end it may never send.
	go func() {
		ssh.DiscardRequests(reqs)
		both()
	}()
	// Gone with the connection, whichever copy is waiting.
	stop := context.AfterFunc(ctx, both)
	defer stop()
	// One side done sending closes that way only, as OpenSSH does: a
	// client that has said all it will, as ssh -W with its input at an
	// end, still hears the answer. A failure, or an end that cannot be
	// closed one way, closes both.
	var copies sync.WaitGroup
	copies.Go(func() {
		if _, err := io.Copy(ch, far); err != nil || ch.CloseWrite() != nil {
			both()
		}
	})
	copies.Go(func() {
		_, err := io.Copy(far, ch)
		half, ok := far.(interface{ CloseWrite() error })
		if err != nil || !ok || half.CloseWrite() != nil {
			both()
		}
	})
	copies.Wait()
	both()
}

// runFiles gives a client the files of a machine and carries the
// session until one end or the other is done.
//
// host is the machine the client asked for, empty for the machine being
// served. ctx ends when the client's connection has finished, and is
// handed to the Filer so it can stop waiting on anything the client was
// the only reader of.
func (s *Server) runFiles(ctx context.Context, nch ssh.NewChannel, host string) {
	if s.cfg.Files == nil {
		_ = nch.Reject(ssh.Prohibited, "this kakel does not offer its files")
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		// The connection has gone, so there is nothing to do but say
		// so.
		s.onError(fmt.Errorf("serve: take a file session: %w", err))
		return
	}
	// Drained rather than answered: nothing is asked down this channel,
	// and sixteen unread requests stop the connection's read loop.
	go ssh.DiscardRequests(reqs)

	if err := s.cfg.Files(ctx, host, ch); err != nil {
		// Said over there as well as here: the client is left holding
		// a stream that stopped, and this is the only account of why.
		if _, werr := io.WriteString(ch.Stderr(), "kakel: "+err.Error()+"\r\n"); werr != nil {
			s.onError(fmt.Errorf("serve: say why a file session stopped: %w", werr))
		}
		s.onError(fmt.Errorf("serve: carry a file session: %w", err))
	}
	if err := ch.Close(); err != nil && !errors.Is(err, io.EOF) {
		s.onError(fmt.Errorf("serve: close a file session: %w", err))
	}
}

// Filer gives a client the files of a machine the window can reach.
//
// host is the machine the client asked for, as the window names it on
// its own panel. Empty is the machine the window is on, which is what a
// client that asked for nothing in particular means.
//
// It is handed a channel and returns when it is finished with it,
// whether because the client went or because it failed. What runs on
// the channel is the window's business.
//
// The channel is not the Filer's to close: it is closed once the Filer
// returns, and whatever the Filer returns is sent to the client on the
// channel's error stream first. A Filer that closes it as well would
// have its own close reported as a failure.
//
// It must return when the client goes, which a channel that has gone
// shows as an end of file on every read. One that waits on anything
// else holds the whole connection open: this window does not say a
// client has left until every session it started has finished.
//
// ctx ends when the client's connection has finished. An end of file on
// the channel does not say which of the two happened, so a Filer that
// would wait for something on the client's behalf asks this instead.
//
// It is called from a goroutine of the server's, one per session a
// client opens.
type Filer func(ctx context.Context, host string, ch io.ReadWriteCloser) error

// starter is how a session request from client c starts what it asks
// for: work in something open, or something new on this machine.
//
// A client that only watches attaches at the size the pane is now, so
// watching does not resize it.
func (s *Server) starter(c *Client, want openSession) func(cols, rows int) (session.Session, Attached, error) {
	return func(cols, rows int) (session.Session, Attached, error) {
		switch {
		case want.Attach != "":
			// Asked again here, as the scope may have changed since the
			// channel was let through, and attaching may resize the pane.
			if sc := c.scopeOf(); sc != nil && !sc.has(want.Attach) {
				return nil, Attached{}, errNotShared
			}
			// A client that only watches, or that does not set sizes,
			// is attached at the pane's size, as attaching may hold the
			// pane at the size asked. With SizePane, serve sizes the
			// pane itself, so none is attached that way.
			watch := !c.mayType() || c.SizeBy() == SizeByHost
			if watch {
				w, h := s.watchSize(want.Attach, uint32(cols), uint32(rows))
				cols, rows = int(w), int(h)
			}
			if s.cfg.Attach == nil {
				return nil, Attached{}, errors.New("this kakel cannot be worked in from elsewhere")
			}
			attach := s.cfg.Attach
			if (watch || s.cfg.SizePane != nil) && s.cfg.Watch != nil {
				attach = s.cfg.Watch
			}
			sess, err := attach(Attached{
				ID:   want.Attach,
				Host: want.AttachHost,
				Kind: want.AttachKind,
			}, cols, rows)
			return sess, Attached{}, err
		case s.cfg.Open == nil:
			return nil, Attached{}, errors.New("this kakel has nothing to open")
		}
		return s.opensFor(c).Open(cols, rows)
	}
}

// runSession starts something for the client to work in, with start,
// and carries it until one end or the other is done.
//
// With confirm, what start opened was opened for this channel before the
// client took it, and the client is asked to answer for it: one gone by
// then never sees it, so it is closed, here and in the pane opened for
// it, rather than left with nobody watching. A client that asks for
// such a channel answers every request that wants an answer.
//
// c is the client the session is for, nil for one no scope touches.
// pane is the pane it attaches to, "" for something new: while c is in
// it, a change of c's scope that leaves it out cuts the session off.
// What c types and the sizes it asks for reach the program only while
// its scope lets it type.
func (s *Server) runSession(ctx context.Context, c *Client, pane string, ch ssh.Channel,
	reqs <-chan *ssh.Request, wantCols, wantRows uint32, confirm bool,
	start func(cols, rows int) (session.Session, Attached, error)) {

	// Clamped here rather than where it was sent from. Nothing stops a
	// client asking for a pane of four billion cells, and this is the
	// end that has to make a terminal that size.
	cols := min(max(int(wantCols), 1), mostCells)
	rows := min(max(int(wantRows), 1), mostCells)

	sess, named, err := start(cols, rows)
	if err != nil {
		s.refuseSession(ch, reqs, err)
		return
	}

	// Cut off if the pane leaves the client's scope, or refused now if
	// it left while this was opening.
	var cut atomic.Bool
	in, forget := c.attach(pane, func() {
		cut.Store(true)
		if err := sess.Close(); err != nil {
			s.onError(fmt.Errorf("serve: close a session: %w", err))
		}
	})
	defer forget()
	if !in {
		_ = sess.Close()
		s.refuseSession(ch, reqs, errNotShared)
		return
	}

	// A pane the client is in, rather than one opened for it, is sized
	// by whoever of the clients in it took it last: see sizing.
	var cl *claim
	var paced *pacedFit
	if pane != "" {
		cl = s.claimPane(c, pane, sess, cols, rows)
		defer s.unclaim(cl)
		if c.limits != nil {
			// A guest's sizes are taken at the pace of a screens fit, so
			// one asking without end cannot shake the host's pane.
			paced = &pacedFit{srv: s, id: pane, cl: cl}
			defer paced.stop()
		}
	}

	// What this window calls it, so the client can tell the pane it is
	// drawing from the row this window publishes for the same thing.
	// Before anything else goes down the channel, and not waited on: a
	// client that does not care drops it.
	//
	// A failure is said and the session carries on. The shell is running
	// and its pane is open here; ending it over a name that did not
	// arrive would cost the user their work to save them a second row.
	if named.ID != "" && !confirm {
		_, err := ch.SendRequest(reqOpened, false, ssh.Marshal(opened(named)))
		if err != nil && !errors.Is(err, io.EOF) {
			s.onError(fmt.Errorf("serve: say what was opened: %w", err))
		}
	}

	// The session goes when the connection does, whether or not either
	// copy below notices. A program that has stopped reading its input
	// leaves the copy into it parked in a write, and the copy out of it
	// parked in a read: without this, a client that vanished would
	// leave both, the program and its pseudo-terminal behind for good.
	closed := make(chan struct{})
	defer close(closed)
	// What the program writes goes out paced by what the client says it
	// took, for a client that says: see stream.go.
	out := newStream(sess)
	if c.Other().Protocol >= pacedProtocol && s.sending == sendPaced {
		// From the first byte: a round trip of output sent before the
		// client said it paces would be as much as SSH's window holds.
		out.pace()
	}
	go func() {
		select {
		case <-ctx.Done():
			out.stop()
			if err := sess.Close(); err != nil {
				s.onError(fmt.Errorf("serve: close a session: %w", err))
			}
		case <-closed:
		}
	}()

	// What the client says about the session while it runs: that its
	// pane changed size, and how much of the output it took.
	go func() {
		for req := range reqs {
			ok := false
			switch req.Type {
			case reqTook:
				var took tookSaid
				if ssh.Unmarshal(req.Payload, &took) == nil {
					out.taken(int(took.Bytes))
					ok = true
				}
			case reqWindowChange:
				var size windowChange
				if err := ssh.Unmarshal(req.Payload, &size); err != nil {
					break
				}
				cols, rows := min(max(int(size.Cols), 1), mostCells), min(max(int(size.Rows), 1), mostCells)
				if cl != nil {
					// Noted whoever asks, and used only while its claim
					// counts; a guest's at the pace a screens fit is.
					if paced != nil {
						paced.ask(cols, rows)
					} else {
						s.resized(cl, cols, rows)
					}
					ok = c.SizeBy() == SizeByClient
					break
				}
				if !c.mayType() {
					// A client that only watches sizes nothing.
					break
				}
				ok = sess.Resize(cols, rows) == nil
			case reqCloseThere:
				// Only what was opened for this channel: an attach to
				// something open here names nothing, and is not closed.
				if s.cfg.CloseOpened != nil && named.ID != "" {
					err := s.cfg.CloseOpened(named)
					if err != nil {
						s.onError(fmt.Errorf("serve: close what was opened: %w", err))
					}
					ok = err == nil
				}
			}
			if req.WantReply {
				_ = req.Reply(ok, nil)
			}
		}
		// The channel is gone: a paced client that went says no more of
		// what it took, and what waits for it to is never sent.
		out.stop()
	}()

	// Asked once the requests above are read, so what the client sends
	// meanwhile cannot hold up its answer.
	//
	// No answer is either: the client closed the channel itself, having
	// taken it, as when its pane closed at once, which leaves what was
	// opened open, as any pane closed there does; or its connection went.
	// Only the second is the end of the connection soon after.
	if confirm {
		if _, err := ch.SendRequest(reqOpened, true, ssh.Marshal(opened(named))); err != nil && connectionGone(ctx) {
			_ = sess.Close()
			if s.cfg.CloseOpened != nil && named.ID != "" {
				_ = s.cfg.CloseOpened(named)
			}
			_ = ch.Close()
			s.onError(fmt.Errorf("serve: the client went before it took the session: %w", err))
			return
		}
	}

	// What the client types, into the program.
	go func() {
		_, err := io.Copy(typed{c: c, into: sess, s: s, claim: cl}, ch)
		if err != nil && !errors.Is(err, io.EOF) {
			// Keystrokes that went nowhere. Nothing above can tell, so
			// it is said here or not at all.
			s.onError(fmt.Errorf("serve: carry what the client typed: %w", err))
		}
		// The client is finished typing. The program is told the same
		// way a local one is told when its terminal closes.
		if err := sess.Close(); err != nil {
			s.onError(fmt.Errorf("serve: close a session: %w", err))
		}
	}()

	// What the program writes, out to the client.
	var copyErr error
	if s.sending == sendRaw {
		_, copyErr = io.Copy(ch, sess)
		if errors.Is(copyErr, io.EOF) {
			copyErr = nil
		}
	} else {
		copyErr = out.run(ch)
	}
	// Closed before it is waited for. The copy above ends when the
	// client goes as well as when the program does, and waiting first
	// would wait for a program nothing has hung up on yet.
	closeErr := sess.Close()
	waitErr := sess.Wait()
	if cut.Load() {
		// Cut off on purpose: said as a refusal, not as the program
		// ending, which it has not.
		if _, err := io.WriteString(ch.Stderr(), "kakel: "+errNotShared.Error()+"\r\n"); err != nil && !Ended(err) {
			s.onError(fmt.Errorf("serve: say why a session was cut off: %w", err))
		}
		waitErr, copyErr, closeErr = refused{errNotShared}, nil, nil
	}

	// A session whose output stopped reaching the client is not a
	// program that ran and finished, whatever the program thinks: the
	// client is holding half a screen and the only end that knows is
	// this one.
	s.endSession(ch, errors.Join(waitErr, copyErr))
	if closeErr != nil {
		s.onError(fmt.Errorf("serve: close a session: %w", closeErr))
	}
	if copyErr != nil {
		s.onError(fmt.Errorf("serve: carry a session: %w", copyErr))
	}
}

// refuseSession tells the client this window could not start anything
// and takes the channel down.
//
// The reason goes on the channel's error stream rather than into the
// bytes of the program, because there is no program: sent the other
// way, a client could not tell this window's words from the output of
// whatever it thought it had started.
func (s *Server) refuseSession(ch ssh.Channel, reqs <-chan *ssh.Request, why error) {
	// Drained even though nothing is answered. The requests a client
	// has already sent arrive down the connection's one read loop, and
	// sixteen unread ones stop it: every other channel on that
	// connection would wait for ever.
	go ssh.DiscardRequests(reqs)

	if _, err := io.WriteString(ch.Stderr(), "kakel: "+why.Error()+"\r\n"); err != nil {
		s.onError(fmt.Errorf("serve: say why a session could not start: %w", err))
	}
	// A failure, not a program that ended cleanly, nor one that ended
	// with no status: said as status 1.
	s.endSession(ch, refused{why})
	s.onError(fmt.Errorf("serve: open a session: %w", why))
}

// endSession says how a session ended and closes the channel.
//
// The status is sent before the channel goes. A client that only saw
// the channel close could not tell a program that finished from a
// connection that dropped, and those are different things to show
// somebody. The program's exit status is all that crosses, 1 for a
// failure that has none: why it failed stays on the machine it happened
// on.
func (s *Server) endSession(ch ssh.Channel, why error) {
	status := uint32(0)
	if why != nil {
		status = 1
		if code, ok := session.Status(why); ok && code > 0 {
			status = uint32(code)
		} else {
			// No status to give: said so, for the client to say what
			// this window does, before the 1 a client of an older build
			// reads.
			_, err := ch.SendRequest(reqExitSignal, false, ssh.Marshal(exitSignal{Signal: signalOf(why)}))
			if err != nil && !errors.Is(err, io.EOF) {
				s.onError(fmt.Errorf("serve: say how a session ended: %w", err))
			}
		}
	}
	_, err := ch.SendRequest(reqExitStatus, false, ssh.Marshal(exitStatus{Status: status}))
	if err != nil && !errors.Is(err, io.EOF) {
		// The client will read this as a connection that dropped, which
		// is nearly true and is the safer of the two readings.
		s.onError(fmt.Errorf("serve: say how a session ended: %w", err))
	}
	// The close is the last thing the client hears, so one that failed
	// is the only account of a channel that did not end cleanly. A
	// connection that has already gone is not one of those, and the
	// second close reports nothing when the first said so: they are one
	// failure, not two.
	if err := ch.CloseWrite(); err != nil && !Ended(err) {
		s.onError(fmt.Errorf("serve: end a session: %w", err))
		_ = ch.Close()
		return
	}
	if err := ch.Close(); err != nil && !Ended(err) {
		s.onError(fmt.Errorf("serve: close a session: %w", err))
	}
}

// refused is a session that could not start, which crosses as the
// failure it is: status 1.
type refused struct{ error }

func (refused) ExitStatus() int { return 1 }

// signalOf is the signal that ended a program, as SSH names one, "" for
// one that gives none.
func signalOf(err error) string {
	if e, ok := errors.AsType[interface {
		error
		Signal() string
	}](err); ok {
		return e.Signal()
	}
	return ""
}

// Attached names something a client asked to work in, as the client was
// told about it.
type Attached struct {
	// ID is the ID of the Open that named it.
	ID string

	// Host and Kind are the machine and the sort of thing that Open said
	// it was. Not the label, which a shell changes every time it sets
	// its title.
	Host, Kind string
}

// Attacher gives a client what is already running in one of this
// window's panes, named by the ID it was sent down the control channel
// and by the machine and kind that ID was said to be.
//
// All three, because an ID is a place in a list that is built afresh: an
// implementation checks what it finds against what the client was told
// it was asking for, and refuses rather than hand over something else.
// That is integrity, not authorisation -- the key the client signed with
// is what says it may be here at all.
//
// What comes back is a session like any other: reading it gives what
// the pane shows, starting with the screen as it stands, and writing to
// it types into the program. Closing it stops watching; the pane goes
// on running here, which is what lets the screen be right again when
// the client leaves.
//
// It is called from a goroutine of the server's, so an implementation
// that reaches into the window has to hand the work to whatever draws.
// cols and rows are how big the watcher's pane is. The window may
// give the pane that size, or may keep its own and let the watcher see
// a screen of another size; either way the watcher has said.
type Attacher func(want Attached, cols, rows int) (session.Session, error)

// Opens are the opens for one client's requests: see Config.ForClient.
type Opens struct {
	Open         Opener
	OpenOn       func(host, command, dir string, cols, rows int) (session.Session, Attached, error)
	OpenIn       func(host, command, dir string, cols, rows int) (session.Session, Attached, error)
	OpenInWindow func(window int, beside string, cols, rows int) (session.Session, Attached, error)
}

// opensFor is what opens things for client c: what ForClient gives, and
// the config's own where it gives none.
func (s *Server) opensFor(c *Client) Opens {
	o := Opens{Open: s.cfg.Open, OpenOn: s.cfg.OpenOn, OpenIn: s.cfg.OpenIn, OpenInWindow: s.cfg.OpenInWindow}
	if s.cfg.ForClient == nil {
		return o
	}
	got := s.cfg.ForClient(c)
	if got.Open != nil && o.Open != nil {
		o.Open = got.Open
	}
	if got.OpenOn != nil && o.OpenOn != nil {
		o.OpenOn = got.OpenOn
	}
	if got.OpenIn != nil && o.OpenIn != nil {
		o.OpenIn = got.OpenIn
	}
	if got.OpenInWindow != nil && o.OpenInWindow != nil {
		o.OpenInWindow = got.OpenInWindow
	}
	return o
}

// Opener starts something for a client to work in, and says what this
// window calls it.
//
// The name is what a client would use to ask for the same thing again,
// and is what lets the client tell the pane it is drawing from the row
// this window publishes for it. An implementation with nothing to call
// it gives the zero Attached, and the client then draws a row of its own
// and one for the published thing.
//
// It is called from a goroutine of the server's, one per session a
// client opens, so an implementation that touches the window has to
// hand the work to whatever draws.
type Opener func(cols, rows int) (session.Session, Attached, error)

// directTarget reads where a direct-tcpip channel goes: a host and a
// port, then where it came from, which is not used.
func directTarget(payload []byte) (string, bool) {
	var want struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(payload, &want); err != nil || want.Port == 0 || want.Port > 65535 || want.Host == "" {
		return "", false
	}
	return net.JoinHostPort(want.Host, strconv.Itoa(int(want.Port))), true
}
