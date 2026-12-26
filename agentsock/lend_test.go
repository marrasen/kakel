package agentsock

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

// signInFor is SSH sign-in data for user, bound to session.
func signInFor(t *testing.T, user string, session []byte) []byte {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewSignerFromKey(priv)
	type req struct {
		Session []byte
		Msg     byte
		User    string
		Service string
		Method  string
		Signed  bool
		Algo    string
		Key     []byte
	}
	return ssh.Marshal(req{session, 50, user, "ssh-connection", "publickey", true, "ssh-ed25519", k.PublicKey().Marshal()})
}

// The user and session of a sign-in are read from it, and nothing from
// what isn't one.
func TestASignInSaysItsUserAndSession(t *testing.T) {
	session := make([]byte, 32)
	session[0] = 7
	data := signInFor(t, "git", session)
	if got := SignInUser(data); got != "git" {
		t.Errorf("SignInUser = %q, want git", got)
	}
	if got := SignInSession(data); string(got) != string(session) {
		t.Errorf("SignInSession = %x, want %x", got, session)
	}
	challenge := append([]byte("gridterm-secrets-v1\x00"), make([]byte, 32)...)
	if SignInUser(challenge) != "" || SignInSession(challenge) != nil {
		t.Error("the vault's challenge read as a sign-in")
	}
}

// session-bind is read only when the host key's signature over the
// session holds.
func TestSessionBindIsChecked(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := ssh.NewSignerFromKey(priv)
	session := make([]byte, 32)
	session[1] = 9
	sig, err := host.Sign(rand.Reader, session)
	if err != nil {
		t.Fatal(err)
	}
	bind := func(session []byte, sig *ssh.Signature) []byte {
		return ssh.Marshal(struct {
			Key, Session, Sig []byte
			Fwd               bool
		}{host.PublicKey().Marshal(), session, ssh.Marshal(sig), false})
	}
	b, err := ReadSessionBind(bind(session, sig))
	if err != nil {
		t.Fatal(err)
	}
	if ssh.FingerprintSHA256(b.HostKey) != ssh.FingerprintSHA256(host.PublicKey()) || string(b.Session) != string(session) {
		t.Fatalf("read %+v", b)
	}
	other := make([]byte, 32)
	if _, err := ReadSessionBind(bind(other, sig)); err == nil {
		t.Fatal("a session-bind whose signature is over another session was taken")
	}
	if _, err := ReadSessionBind([]byte("junk")); err == nil {
		t.Fatal("junk was taken as a session-bind")
	}
}

// The machine an ssh command line signs in to, as typed, whatever
// options come before it.
func TestDestinationOfAnSSHCommand(t *testing.T) {
	cases := []struct {
		cmd  []string
		want string
	}{
		{[]string{"ssh", "-T", "git@github.com"}, "github.com"},
		{[]string{"/usr/bin/ssh", "-o", "SendEnv=GIT_PROTOCOL", "git@github.com", "git-upload-pack 'me/repo'"}, "github.com"},
		{[]string{"ssh", "-p", "2222", "-i", "key", "nas"}, "nas"},
		{[]string{"ssh", "-p2222", "-vT", "me@nas.lan", "ls"}, "nas.lan"},
		{[]string{"ssh", "-l", "git", "github.com"}, "github.com"},
		{[]string{"ssh", "ssh://git@github.com:22/me/repo"}, "github.com"},
		{[]string{"ssh", "--", "host"}, "host"},
		{[]string{"C:\\Windows\\System32\\OpenSSH\\ssh.exe", "git@github.com"}, "github.com"},
		{[]string{"git", "push"}, ""},
		{[]string{"ssh", "-T"}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Destination(c.cmd); got != c.want {
			t.Errorf("Destination(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}
