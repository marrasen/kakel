package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/netmember"
)

// The way on for a computer whose network can't be read, and perhaps never will,
// as its keys are lost or its files damaged: Try again opens it once the keys are
// back, and Set aside… moves its folder, with that of the hub here, into one
// beside them (netmember.SetAside). The same two go for a recovery that was
// signed, and isn't in its place as a network yet.

// NetworkSetAside asks whether to set aside the network that can't be read, or
// the recovery that waits, and does on a yes.
type NetworkSetAside struct{}

// The titles of what goes wrong with a set-aside, and of its end.
const (
	asideFailed = "Couldn't set the network aside"
	asideDone   = "The network is set aside"
)

// openWords is what to do about a network that can't be read.
const openWords = "Open Settings › Network: Try again opens it once its keys are back, and Set aside… lets you create, join or recover a network here."

// errRecoveryWaits says that a recovery signed here waits.
var errRecoveryWaits = errors.New("a recovery that you signed waits on this computer. See what it waits for in Settings › Network")

// findNetwork is the network under root, nil for none, once a set-aside that
// kakel stopped in the middle of is finished: to is the folder it is in then.
func findNetwork(root string) (m *netmember.Member, to string, err error) {
	if to, err = netmember.MendAside(root); err != nil {
		return nil, "", err
	}
	if to != "" {
		log.Printf("network: kakel closed as a network was set aside, and that is finished now: it is in %s", to)
	}
	m, err = netmember.Find(root)
	return m, to, err
}

// netAsideSaid says where the network set aside is, "" for none.
func (a *app) netAsideSaid(to string) {
	if to != "" {
		a.worked(asideDone, "Its folder is in "+to+" now. If its keys come back, USAGE.md says how to put it back, under “kakel can't open your network”.", "")
	}
}

// netKeeps notes why a recovery that was signed waits here, nil once it doesn't.
func (a *app) netKeeps(err error) {
	a.net.keptStuck = false
	if err == nil {
		a.net.kept, a.net.keptKeyring = "", false
		return
	}
	_, a.net.keptKeyring = errors.AsType[*keyseal.KeyringError](err)
	a.net.keptKeyring = a.net.keptKeyring || errors.Is(err, netmember.ErrSignedUnread)
	a.net.kept = reason(err)
}

// netKept refuses a change that another network comes of, while a recovery that
// was signed waits here.
func (a *app) netKept() error {
	root, err := a.networkRoot()
	if err != nil {
		return err
	}
	if netmember.HowRescue(root) <= netmember.RescueUnsigned {
		return nil
	}
	if a.net.kept == "" {
		a.net.kept = "It was signed, and isn't done yet."
	}
	return errRecoveryWaits
}

// asideHub is the folder of the hub that goes with what l sets aside, "" for
// none. A folder made for a recovery goes with that alone.
func asideHub(root, dir string, l netmember.AsideLook) string {
	ofRescue := loadHubKept(dir).Recover && netmember.Rescuing(root)
	if !fileAt(dir) || ofRescue != l.Rescue {
		return ""
	}
	return dir
}

// networkSetAside asks whether to set the network aside, and does on a yes.
func (a *app) networkSetAside() {
	if a.net.m != nil || a.net.busy != "" || a.net.recover.r != nil || a.net.unread == "" && a.net.kept == "" {
		return
	}
	root, err := a.networkRoot()
	if err != nil {
		a.failed(asideFailed, reason(err))
		return
	}
	l := netmember.LookAside(root)
	hub := asideHub(root, filepath.Join(root, "hub"), l)
	to := netmember.AsideTo(root, time.Now())
	a.net.busy = "Waiting for your answer…"
	q := AsideQuestion(l, hub, to, a.net.unreadKeyring || a.net.keptKeyring)
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.toLoop(func() {
			a.net.busy = ""
			if err != nil || !ans.Yes {
				if a.net.kept != "" {
					// Its next try may have come while the question was open.
					a.recoverGoOn(root)
				}
			} else {
				a.netSetsAside(root, to)
			}
			a.showNetwork()
		})
	}()
}

// AsideQuestion asks whether to set l aside, with the hub's folder hub, into the
// folder to. keyring says that the system keyring may only be locked.
func AsideQuestion(l netmember.AsideLook, hub, to string, keyring bool) Ask {
	q := Ask{Title: "Set this network aside?", Yes: "Set aside", Danger: true, Wide: true,
		Facts: []AskFact{{Label: "Moved to", Name: to}}}
	if hub != "" {
		q.Facts[0].Note = "With the folder of the hub on this computer."
	}
	first := "Choose Try again first. If it works, nothing is lost."
	if keyring {
		first = "Try this first: unlock the system keyring, or sign out and in again, and choose Try again. Then nothing is lost."
	}
	if l.Rescue {
		q.Title = "Set this recovery aside?"
		q.Text = first + "\n\n" +
			"Lost here: the network that you recovered, and its new recovery sheet, which is only in this folder. If your hub took the recovery, the sheet you have is used up.\n\n" +
			"Not lost: any other computers in the network keep it, and one of them can add this one again. Nothing is deleted, as the folder is only moved."
		return q
	}
	lost := "this computer's place in the network, and changes it hasn't sent to your other computers yet."
	if l.Sheet {
		lost += " Its newest recovery sheet is only in this folder too, as you haven't said that it is on paper."
	}
	if hub != "" {
		lost += " This computer was the network's hub: your other computers can't meet from different places until there is a hub again."
	}
	q.Text = first + "\n\nLost here: " + lost + "\n\n" +
		"Not lost: any other computers in the network keep it, and what is shared in it. One of them can add this one again, or you recover it here with your recovery sheet. " +
		"Nothing is deleted, as the folder is only moved.\n\n" +
		"Is this the network's only computer? Then your recovery sheet can't bring it back without a backup file."
	return q
}

// netSetsAside moves what there is of the network under root into the folder to.
// When it can be opened after all, it is.
func (a *app) netSetsAside(root, to string) {
	a.netProblem("open", nil)
	a.net.busy = "Setting the network aside…"
	closed := a.hubLetGo()
	var m *netmember.Member
	var port int
	a.netStep(func(context.Context) (err error) {
		closed()
		var before string
		if m, before, err = findNetwork(root); err == nil && m != nil {
			return nil
		}
		if before != "" {
			// The one that was to go is gone already.
			to = before
			return nil
		}
		dir := filepath.Join(root, "hub")
		hub := asideHub(root, dir, netmember.LookAside(root))
		if hub != "" {
			if err := hubFree(hub); err != nil {
				return err
			}
			port = loadHubKept(hub).Port
		}
		if fileAt(to) {
			to = netmember.AsideTo(root, time.Now())
		}
		return netmember.SetAside(root, to, hub)
	}, func(err error) {
		a.net.busy = ""
		switch {
		case err != nil:
			if !errors.Is(err, errHubLocked) {
				err = fmt.Errorf("%w. See that no other program has a file in it open, and try again", err)
			}
			if a.net.unread != "" {
				a.netProblem("open", err)
			}
			log.Printf("network: set aside: %v", err)
			a.failed(asideFailed, reason(err))
			if a.net.kept != "" {
				a.recoverGoOn(root)
			}
		case m != nil:
			a.netOpened(root, m)
			a.notify("Your network is open again", "Its keys are back, so it isn't set aside.", "")
		default:
			log.Printf("network: set aside, as its user said: it is in %s", to)
			a.netKeeps(nil)
			// The router may lead this port here: the next hub has it too.
			a.hub.kept, a.hub.keptRead, a.hub.plan, a.hub.planPort, a.hub.port, a.hub.problem = hubKept{}, false, nil, port, 0, ""
			a.netFound(root, nil)
			a.netAsideSaid(to)
		}
	})
}

// fileAt reports whether something is at path, or may be.
func fileAt(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// hubFree fails when another kakel runs the hub kept in dir.
func hubFree(dir string) error {
	lock, err := lockHub(dir)
	if err == nil {
		unlockHub(lock)
	}
	if errors.Is(err, errHubLocked) {
		return err
	}
	return nil
}
