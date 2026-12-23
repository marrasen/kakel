package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/internal/sshtest"
)

// newSigner is a fresh Ed25519 key.
func newSigner(t *testing.T) (ssh.Signer, ed25519.PrivateKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s, priv
}

// holdKeys puts n fresh keys in ring as keys from the secrets, and returns
// them in the order the ring offers them.
func holdKeys(t *testing.T, ring *Ring, n int) []ssh.Signer {
	t.Helper()
	for i := range n {
		s, _ := newSigner(t)
		ring.Hold(fmt.Sprintf("%sitem%02d", HeldPrefix, i), s)
	}
	return ring.HeldSigners()
}

// fp is a key's fingerprint, as the test server notes what it was offered.
func fp(s ssh.Signer) string { return ssh.FingerprintSHA256(s.PublicKey()) }

// noneTwice fails when the server was asked about a key twice.
func noneTwice(t *testing.T, offered []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, o := range offered {
		if seen[o] {
			t.Fatalf("a key was offered twice: %v", offered)
		}
		seen[o] = true
	}
}

// Six SSH keys in the secrets, from the user's computers together, used to go
// before the key file named for the server, and a server that hangs up after
// six refused no longer let in a user it took before (#516).
func TestSSHKeysInTheSecretsDontCrowdOutTheKeyFileNamed(t *testing.T) {
	s := sshtest.New(t)
	plain := sshtest.WriteKey(t)
	s.Accept(sshtest.Fingerprint(t, plain))
	ring := NewRing()
	holdKeys(t, ring, 6)
	cfg := keyConfig(t, s, plain)
	cfg.Ring = ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("with 6 SSH keys in the secrets, the key file named no longer signs in: %v", err)
	}
	_ = c.Close()
	if got := s.Offered(); len(got) != 1 {
		t.Fatalf("offered %d keys before the one named, want it first: %v", len(got), got)
	}
}

// The same with the usual key file in ~/.ssh, named nowhere: it is what kakel
// offered before the secrets held SSH keys, so it goes before them.
func TestSSHKeysInTheSecretsGoAfterTheUsualKeyFile(t *testing.T) {
	plain := sshtest.WriteKey(t)
	homeWith(t, "id_ed25519", plain)
	s := sshtest.New(t)
	s.Accept(sshtest.Fingerprint(t, plain))
	ring := NewRing()
	holdKeys(t, ring, 6)
	cfg := testConfig(t, s)
	cfg.NoIdentities = false
	cfg.Ring = ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("with 6 SSH keys in the secrets, ~/.ssh/id_ed25519 no longer signs in: %v", err)
	}
	_ = c.Close()
	if got := s.Offered(); len(got) != 1 {
		t.Fatalf("offered %d keys before ~/.ssh/id_ed25519, want it first: %v", len(got), got)
	}
}

// A user with a dozen keys gets in to a server that hangs up after six it
// refuses: kakel connects again with the keys not offered yet, each key once,
// and asks for no password while keys are left. With two tries, it gets in
// with six keys.
func TestKeysPastMaxAuthTriesGetIn(t *testing.T) {
	for _, c := range []struct{ tries, keys int }{{6, 12}, {6, 18}, {2, 6}} {
		t.Run(fmt.Sprintf("%d keys, MaxAuthTries %d", c.keys, c.tries), func(t *testing.T) {
			s := sshtest.NewWithTries(t, c.tries)
			ring := NewRing()
			held := holdKeys(t, ring, c.keys)
			last := fp(held[c.keys-1])
			s.Accept(last)
			cfg := testConfig(t, s)
			ask := newTestAsk()
			cfg.Ask, cfg.Ring = ask, ring

			conn, err := Connect(t.Context(), cfg)
			if err != nil {
				t.Fatalf("the last key let in: %v", err)
			}
			_ = conn.Close()
			got := s.Offered()
			noneTwice(t, got)
			if len(got) != c.keys || got[c.keys-1] != last {
				t.Fatalf("offered %v, want each key once, the one let in last", got)
			}
			if _, pw, _ := ask.asked(); pw != 0 {
				t.Fatalf("a password was asked for %d times while keys were left", pw)
			}
		})
	}
}

// Connecting again is bounded: a server that hangs up after two tries and
// takes the 12th key of 12 is given up on, as OpenSSH would shut the address
// out for a while.
func TestConnectingAgainIsBounded(t *testing.T) {
	s := sshtest.NewWithTries(t, 2)
	ring := NewRing()
	held := holdKeys(t, ring, 12)
	s.Accept(fp(held[11]))
	cfg := testConfig(t, s)
	cfg.Ring = ring

	if _, err := Connect(t.Context(), cfg); err == nil {
		t.Fatal("connected on the 6th connection: want it bounded at 3")
	}
	if n := len(s.Offered()); n != 2*(maxAgain+1) {
		t.Fatalf("offered %d keys, want %d over %d connections", n, 2*(maxAgain+1), maxAgain+1)
	}
}

// The key that let a login in goes first the next time.
func TestTheKeyThatLetYouInLastTimeGoesFirst(t *testing.T) {
	s := sshtest.New(t)
	ring := NewRing()
	held := holdKeys(t, ring, 9)
	s.Accept(fp(held[8]))
	cfg := testConfig(t, s)
	cfg.Ring = ring

	for range 2 {
		c, err := Connect(t.Context(), cfg)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		_ = c.Close()
	}
	got := s.Offered()
	if len(got) != 10 || got[9] != fp(held[8]) {
		t.Fatalf("the second connection offered %v, want the key let in first", got[min(9, len(got)):])
	}
}

// keyringAgent is an agent holding n fresh keys.
func keyringAgent(t *testing.T, n int) (agentSource, []ssh.Signer) {
	t.Helper()
	kr := agent.NewKeyring()
	for range n {
		_, priv := newSigner(t)
		if err := kr.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
			t.Fatal(err)
		}
	}
	signers, err := kr.Signers()
	if err != nil {
		t.Fatal(err)
	}
	return func() (io.Closer, agent.Agent, error) {
		return closerFunc(func() error { return nil }), kr, nil
	}, signers
}

// With an agent holding keys too: the usual key file, then the agent's, then
// the secrets', and the one the server takes is reached though it hangs up
// after six.
func TestAKeyInTheSecretsIsReachedPastTheAgentsKeys(t *testing.T) {
	s := sshtest.NewWithTries(t, 6)
	plain := sshtest.WriteKey(t)
	homeWith(t, "id_ed25519", plain)
	ring := NewRing()
	held := holdKeys(t, ring, 4)
	s.Accept(fp(held[3]))
	source, agents := keyringAgent(t, 5)
	cfg := testConfig(t, s)
	cfg.NoIdentities, cfg.NoAgent, cfg.agent, cfg.Ring = false, false, source, ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("key file, 5 in the agent, 4 in the secrets, MaxAuthTries 6: %v", err)
	}
	_ = c.Close()
	got := s.Offered()
	noneTwice(t, got)
	want := []string{sshtest.Fingerprint(t, plain)}
	for _, a := range agents {
		want = append(want, fp(a))
	}
	for _, h := range held {
		want = append(want, fp(h))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("offered\n%v\nwant the file, the agent's, then the secrets'\n%v", got, want)
	}
}

// With a key file named for the server that asks for its passphrase, every
// key that asks nothing but the agent's goes first, then the question, then
// the agent's, which may be slow.
func TestANamedKeyThatAsksComesAfterTheKeysInHand(t *testing.T) {
	path := sshtest.WriteEncryptedKey(t, testPassphrase)
	ring := NewRing()
	holdKeys(t, ring, 2)
	source, _ := keyringAgent(t, 1)
	cfg := Config{Identities: []string{path}, Ring: ring, Ask: &testAsk{passphrase: testPassphrase}, agent: source}
	a, err := authMethods(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	got := rungs(a)
	held, key, ag := slices.Index(got, "the SSH keys in your secrets"), slices.Index(got, "the private key "+path), slices.Index(got, "the keys the SSH agent holds")
	if held < 0 || key < 0 || ag < 0 || held > key || key > ag {
		t.Fatalf("the ladder is %v", got)
	}
}

// Through a jump host, as far as the machine past it.
func TestKeysPastMaxAuthTriesGetInThroughAJumpHost(t *testing.T) {
	jump := sshtest.New(t)
	far := sshtest.NewWithTries(t, 2)
	ring := NewRing()
	held := holdKeys(t, ring, 6)
	far.Accept(fp(held[5]))

	via, err := Connect(t.Context(), testConfig(t, jump))
	if err != nil {
		t.Fatalf("connect to the jump host: %v", err)
	}
	defer func() { _ = via.Close() }()
	cfg := testConfig(t, far)
	cfg.Ring = ring
	c, err := via.Through(t.Context(), cfg)
	if err != nil {
		t.Fatalf("6 keys through a jump host, MaxAuthTries 2: %v", err)
	}
	_ = c.Close()
	noneTwice(t, far.Offered())
}

// Keys used up, a password is asked for once, and lets the user in.
func TestAPasswordIsAskedForOnceTheKeysAreUsedUp(t *testing.T) {
	s := sshtest.NewWithTries(t, 6)
	other, _ := newSigner(t)
	s.Accept(fp(other))
	ring := NewRing()
	holdKeys(t, ring, 8)
	cfg := testConfig(t, s)
	ask := newTestAsk()
	cfg.Ask, cfg.Ring = ask, ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("8 keys refused, then the password: %v", err)
	}
	_ = c.Close()
	got := s.Offered()
	noneTwice(t, got)
	if len(got) != 8 {
		t.Fatalf("offered %d keys before the password, want all 8", len(got))
	}
	if _, pw, _ := ask.asked(); pw != 1 {
		t.Fatalf("the password was asked for %d times, want once", pw)
	}
}

// Every key refused by a server that hangs up says the keys were refused,
// as any refusal does.
func TestEveryKeyRefusedByAServerThatHangsUpSaysSo(t *testing.T) {
	s := sshtest.NewWithTries(t, 2)
	other, _ := newSigner(t)
	s.Accept(fp(other))
	ring := NewRing()
	holdKeys(t, ring, 5)
	// 5 keys over 3 connections of 2 tries.
	cfg := testConfig(t, s)
	cfg.Ask, cfg.Ring = nil, ring

	_, err := Connect(t.Context(), cfg)
	if err == nil || !Refused(err) {
		t.Fatalf("got %v, want the keys said to be refused", err)
	}
	noneTwice(t, s.Offered())
	if n := len(s.Offered()); n != 5 {
		t.Fatalf("offered %d keys, want all 5", n)
	}
}

// A connection started while the secrets' keys are being opened, just after
// an unlock, waits for them a little and signs in with them.
func TestAConnectionWaitsForTheKeysBeingOpened(t *testing.T) {
	s := sshtest.New(t)
	key, _ := newSigner(t)
	s.Accept(fp(key))
	ring := NewRing()
	done := ring.Loading()
	go func() {
		time.Sleep(100 * time.Millisecond)
		ring.Hold(HeldPrefix+"item", key)
		done()
	}()
	cfg := testConfig(t, s)
	cfg.Ring = ring
	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("started as the keys were being opened: %v", err)
	}
	_ = c.Close()
}

// The wait is bounded: keys that take too long are gone on without.
func TestTheWaitForTheKeysBeingOpenedIsBounded(t *testing.T) {
	ring := NewRing()
	done := ring.Loading()
	defer done()
	start := time.Now()
	if ring.WaitLoaded(t.Context(), 50*time.Millisecond) {
		t.Fatal("said the keys were opened while they still were being")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("waited %v", took)
	}
	done()
	if !ring.WaitLoaded(t.Context(), time.Hour) {
		t.Fatal("waited for keys opened already")
	}
}

// An ordinary user who never syncs anything: four keys in
// the agent, none of them taken, then a saved password gone stale and one
// typed wrong. A server with MaxAuthTries 6 hangs up on the second password,
// as OpenSSH does. Before #570 the error said just that ("too many
// authentication failures"). Now it says "it hung up after refusing every key
// offered", which is untrue: it hung up over the passwords, and the user is
// sent after their keys.
func TestWrongPasswordsAreNotSaidToBeKeysRefused(t *testing.T) {
	s := sshtest.NewWithTries(t, 6)
	other, _ := newSigner(t)
	s.Accept(fp(other))
	source, _ := keyringAgent(t, 4)
	cfg := testConfig(t, s)
	ask := newTestAsk()
	ask.password = "stale"
	cfg.Ask, cfg.NoAgent, cfg.agent = ask, false, source

	_, err := Connect(t.Context(), cfg)
	if err == nil {
		t.Fatal("connected with a wrong password")
	}
	if _, pw, _ := ask.asked(); pw == 0 {
		t.Fatalf("no password was asked for: %v", err)
	}
	if strings.Contains(err.Error(), "refusing every key offered") || Refused(err) {
		t.Fatalf("passwords refused are said to be keys refused: %v", err)
	}
}

// Given up on after connecting again twice, with keys still not offered, it
// says every key offered was refused: true of the ones offered, but it reads
// as "your keys don't work" while a key that might was never tried.
func TestGivingUpWithKeysLeftSaysSoAndWhatToDo(t *testing.T) {
	s := sshtest.NewWithTries(t, 2)
	ring := NewRing()
	held := holdKeys(t, ring, 12)
	s.Accept(fp(held[11]))
	cfg := testConfig(t, s)
	cfg.Ring = ring

	_, err := Connect(t.Context(), cfg)
	if err == nil {
		t.Fatal("connected")
	}
	if strings.Contains(err.Error(), "refusing every key offered") || Refused(err) {
		t.Fatalf("6 of 12 keys offered, and it says: %v", err)
	}
	if !strings.Contains(err.Error(), "Key file") {
		t.Fatalf("it doesn't say what to do: %v", err)
	}
}

// Six keys, none taken, a server that takes the password and hangs up after
// six refused: with seven keys the password is asked for on the connection
// made again, with exactly six it never is. Kakel connects once more
// for the password.
func TestExactlyMaxAuthTriesKeysStillGetAPassword(t *testing.T) {
	s := sshtest.NewWithTries(t, 6)
	other, _ := newSigner(t)
	s.Accept(fp(other))
	ring := NewRing()
	holdKeys(t, ring, 6)
	cfg := testConfig(t, s)
	ask := newTestAsk()
	cfg.Ask, cfg.Ring = ask, ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		_, pw, _ := ask.asked()
		t.Fatalf("6 keys refused, password asked %d times: %v", pw, err)
	}
	_ = c.Close()
	if n := len(s.Offered()); n != 6 {
		t.Errorf("offered %d keys, want each of the 6 once", n)
	}
}

// A key already unlocked in this session goes before the key file named for
// the server that asks for its passphrase: no question where none was asked
// before.
func TestAKeyUnlockedAlreadyGoesBeforeANamedKeyThatAsks(t *testing.T) {
	s := sshtest.New(t)
	ring := NewRing()
	open := sshtest.WriteEncryptedKey(t, testPassphrase)
	if _, err := ring.Unlock(t.Context(), open, &testAsk{passphrase: testPassphrase}); err != nil {
		t.Fatal(err)
	}
	s.Accept(sshtest.Fingerprint(t, open, testPassphrase))
	named := sshtest.WriteEncryptedKey(t, "other words")
	cfg := keyConfig(t, s, named)
	ask := newTestAsk()
	cfg.Ask, cfg.Ring = ask, ring

	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	_ = c.Close()
	if keys, _, _ := ask.asked(); len(keys) != 0 {
		t.Fatalf("asked for the passphrase of %v, with a key that lets in unlocked already", keys)
	}
}

// noKeysAgent is an agent that runs and holds no key, as Windows' own does
// until one is added: its answer is a nil list, as x/crypto's client gives.
type noKeysAgent struct{ agent.Agent }

func (noKeysAgent) Signers() ([]ssh.Signer, error) { return nil, nil }

// An agent that holds nothing has no key left to offer once it has said so,
// though its answer is nil.
func TestAnEmptyAgentHasNoKeysLeftToOffer(t *testing.T) {
	cfg := testConfig(t, sshtest.New(t))
	cfg.Ask, cfg.NoAgent, cfg.agent = nil, false, func() (io.Closer, agent.Agent, error) {
		return closerFunc(func() error { return nil }), noKeysAgent{agent.NewKeyring()}, nil
	}
	a, err := authMethods(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	if !a.agentLeft() {
		t.Fatal("an agent not asked yet is said to have no key left")
	}
	climbed(t, a)
	if a.agentLeft() {
		t.Error("an agent that holds no key is said to have one left")
	}
}
