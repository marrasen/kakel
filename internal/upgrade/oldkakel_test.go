package upgrade_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The released kakel the tests move a network over from: built from its
// tag, with a small program of its own around its packages.
const oldTag = "v0.12.2-beta.31"

// oldMain is that program. Each command runs one step of the released
// code, as its app would, and says what came of it on stdout as JSON.
const oldMain = `package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

func say(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }

func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }

func admin(root string) ed25519.PrivateKey {
	b, err := os.ReadFile(filepath.Join(root, "admin_seed"))
	if err != nil {
		fail(err)
	}
	seed, _ := base64.StdEncoding.DecodeString(string(b))
	return ed25519.NewKeyFromSeed(seed)
}

func newAdmin(root string) ed25519.PrivateKey {
	k, err := netmember.NewAdminKey()
	if err != nil {
		fail(err)
	}
	_ = os.MkdirAll(root, 0o700)
	if err := os.WriteFile(filepath.Join(root, "admin_seed"), []byte(base64.StdEncoding.EncodeToString(k.Seed())), 0o600); err != nil {
		fail(err)
	}
	return k
}

func member(root string) *netmember.Member {
	m, err := netmember.Find(root)
	if err != nil || m == nil {
		fail(fmt.Errorf("no network under %s: %v", root, err))
	}
	return m
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := os.Args[1:]
	switch args[0] {
	case "relay":
		// relay dir listen: runs the released network relay, over TCP.
		s, err := relay.NewNetworkServer(args[1])
		if err != nil {
			fail(err)
		}
		ln, err := net.Listen("tcp", args[2])
		if err != nil {
			fail(err)
		}
		out := map[string]string{"addr": ln.Addr().String(), "fingerprint": relay.Fingerprint(s.Pin())}
		if !s.Owned() {
			if out["claim"], err = relay.NewNetworkClaim(args[1]); err != nil {
				fail(err)
			}
		}
		say(out)
		fail(s.Serve(ln))
	case "create":
		// create root addr fingerprint claim
		pin, err := relay.ParseFingerprint(args[3])
		if err != nil {
			fail(err)
		}
		_, _, err = netmember.Create(ctx, args[1], netmember.CreateRequest{Name: "Home", DeviceName: "old laptop",
			Relay: network.Relay{Address: args[2], Pin: pin}, Claim: args[4], Admin: newAdmin(args[1]), AdminItem: "item"})
		if err != nil {
			fail(err)
		}
		say("created")
	case "invite":
		// invite root role
		inv, err := member(args[1]).Invite(ctx, network.Role(args[2]), time.Now())
		if err != nil {
			fail(err)
		}
		say(map[string]string{"link": inv.Link, "id": inv.Invite.ID()})
	case "approve":
		// approve root id: waits for the enrolment, and approves it.
		m := member(args[1])
		for {
			e, ok, err := m.Enrolment(ctx, args[2], time.Now())
			if err != nil {
				fail(err)
			}
			if ok {
				if err := m.Approve(ctx, e, admin(args[1])); err != nil {
					fail(err)
				}
				say("approved")
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	case "join":
		// join root link: joins, and waits for approval.
		k := newAdmin(args[1])
		m, err := netmember.Join(ctx, args[1], netmember.JoinRequest{Link: args[2], DeviceName: "old desktop",
			Admin: k.Public().(ed25519.PublicKey), AdminItem: "item"}, time.Now())
		if err != nil {
			fail(err)
		}
		for {
			ok, err := m.Approved(ctx)
			if err != nil {
				fail(err)
			}
			if ok {
				say("joined")
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	case "sync":
		// sync root: syncs with each relay, and says the newest roster.
		m := member(args[1])
		rls, err := m.Relays()
		if err != nil {
			fail(err)
		}
		for _, rl := range rls {
			c := m.ClientOf(rl)
			if _, _, err := m.Sync(ctx, c, 0); err != nil {
				fail(err)
			}
			c.Close()
		}
		_, sr, err := m.Store.Roster()
		if err != nil {
			fail(err)
		}
		say(map[string]any{"roster": string(sr.Data)})
	case "wireguard":
		// wireguard root key64 port: an admin's change to the first
		// relay's entry, signed by the released kakel.
		m := member(args[1])
		rls, err := m.Relays()
		if err != nil {
			fail(err)
		}
		key, _ := base64.StdEncoding.DecodeString(args[2])
		var port int
		fmt.Sscan(args[3], &port)
		if err := m.SetRelayWireGuard(ctx, admin(args[1]), rls[0].Address, network.RelayWG{Key: key, Port: port}); err != nil {
			fail(err)
		}
		say("signed")
	case "parse":
		// parse link: what the released kakel says of an invite.
		_, _, err := netmember.ReadInvite(args[1], time.Now())
		if err != nil {
			say(map[string]string{"error": err.Error()})
			return
		}
		say(map[string]string{"error": ""})
	}
}
`

var (
	oldOnce sync.Once
	oldBin  string
	oldWhy  string
)

// oldKakel is the released kakel's program, built once; the test is
// skipped where its tag is not in the repository, as in a shallow clone.
func oldKakel(t *testing.T) string {
	t.Helper()
	oldOnce.Do(func() {
		top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
		if err != nil {
			oldWhy = "not in a git repository"
			return
		}
		root := strings.TrimSpace(string(top))
		if err := exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", oldTag+"^{commit}").Run(); err != nil {
			oldWhy = "the tag " + oldTag + " is not here: fetch the tags to run this test"
			return
		}
		dir, err := os.MkdirTemp("", "kakel-old-")
		if err != nil {
			oldWhy = err.Error()
			return
		}
		archive := exec.Command("git", "-C", root, "archive", oldTag)
		untar := exec.Command("tar", "-x", "-C", dir)
		pipe, _ := archive.StdoutPipe()
		untar.Stdin = pipe
		if err := untar.Start(); err != nil {
			oldWhy = err.Error()
			return
		}
		if err := archive.Run(); err != nil {
			oldWhy = "git archive: " + err.Error()
			return
		}
		if err := untar.Wait(); err != nil {
			oldWhy = "tar: " + err.Error()
			return
		}
		main := filepath.Join(dir, "cmd", "oldkakel")
		if err := os.MkdirAll(main, 0o755); err != nil {
			oldWhy = err.Error()
			return
		}
		if err := os.WriteFile(filepath.Join(main, "main.go"), []byte(oldMain), 0o644); err != nil {
			oldWhy = err.Error()
			return
		}
		bin := filepath.Join(dir, "oldkakel")
		build := exec.Command("go", "build", "-o", bin, "./cmd/oldkakel")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
		if out, err := build.CombinedOutput(); err != nil {
			oldWhy = fmt.Sprintf("building %s: %v\n%s", oldTag, err, out)
			return
		}
		oldBin = bin
	})
	if oldBin == "" {
		// CI fetches the tag (.github/workflows/tests.yml) and says so:
		// there the test must run, not pass by skipping.
		if os.Getenv("KAKEL_OLD_TAG") != "" {
			t.Fatal(oldWhy)
		}
		t.Skip(oldWhy)
	}
	return oldBin
}

// old runs one step of the released kakel, and reads what it said into
// out, when out is not nil.
func old(t *testing.T, out any, args ...string) {
	t.Helper()
	if err := oldTry(t, out, args...); err != nil {
		t.Fatalf("%s %s: %v", oldTag, args[0], err)
	}
}

// oldTry is old, with its error returned.
func oldTry(t *testing.T, out any, args ...string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, oldKakel(t), args...)
	cmd.Env = append(os.Environ(), "KAKEL_KEYSEAL=off")
	var errs strings.Builder
	cmd.Stderr = &errs
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%v: %s", err, errs.String())
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// oldStart starts a step that goes on, and reads its first line into
// out. It is stopped with the test.
func oldStart(t *testing.T, out any, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(oldKakel(t), args...)
	cmd.Env = append(os.Environ(), "KAKEL_KEYSEAL=off")
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil {
		t.Fatalf("%s %s said nothing: %v", oldTag, args[0], err)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(line), out); err != nil {
			t.Fatal(err)
		}
	}
	go func() { _, _ = io.Copy(io.Discard, pipe) }()
	return cmd
}
