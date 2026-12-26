//go:build !js

package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/webbundle"
)

// The web client kakel's page on a phone runs (review/phone-kakel-plan.md,
// "The page"). The hub shows the newest signed one it has: its own, built
// into it, or one a computer of the network gave it (PutPageClient), as a
// kakel gives a relay its own for shares. A hub built without one, that
// no computer gave one, says so on the page.

// netBundle is the door a kakel gives the hub its web client on.
const netBundle = "bundle"

// mostPageClients is how many web clients computers gave the hub that it
// keeps: the newest, and the one before, for a page that loaded it as the
// newest came.
const mostPageClients = 2

// pageClient is a web client kakel's page can run: the bundle, what kakel
// it is of, and its first file as the page serves it.
type pageClient struct {
	b *Bundle
	// version is the version of the kakel it is of, as build.Version says
	// it.
	version string
	// index is its index.html made the page's first file (pageIndex).
	index []byte
}

// pageClients are the web clients the hub has for kakel's page.
type pageClients struct {
	once sync.Once
	// bundle is where the hub's own comes from: webbundle's, a test's
	// own. own is it, nil when it has none, and ownWhy why not.
	bundle func() (zipped, sig []byte, ok bool)
	own    *pageClient
	ownWhy string

	mu sync.Mutex
	// given are those computers gave it, the newest last.
	given []*pageClient
}

// ownClient is the hub's own web client, made ready the first time it is
// asked for, or nil with why there is none.
func (s *NetworkServer) ownClient() (*pageClient, string) {
	p := &s.clients
	p.once.Do(func() {
		from := p.bundle
		if from == nil {
			from = webbundle.Bundle
		}
		zipped, sig, ok := from()
		if !ok {
			p.ownWhy = "this hub's kakel was built without a web client"
			return
		}
		b, err := OpenBundle(zipped)
		if err != nil {
			p.ownWhy = "this hub's own web client is damaged: " + err.Error()
			return
		}
		if !b.signedWith(s.splice.key, string(sig)) {
			p.ownWhy = "this hub's own web client isn't signed by kakel's release key"
			return
		}
		c, err := newPageClient(b, build.Version())
		if err != nil {
			p.ownWhy = "this hub's own web client " + err.Error()
			return
		}
		p.own = c
	})
	return p.own, p.ownWhy
}

// pageClient is the newest web client the hub has for kakel's page, or nil
// with why it has none.
func (s *NetworkServer) pageClient() (*pageClient, string) {
	own, why := s.ownClient()
	s.clients.mu.Lock()
	defer s.clients.mu.Unlock()
	best := own
	for _, c := range s.clients.given {
		if best == nil || newerVersion(c.version, best.version) {
			best = c
		}
	}
	if best == nil {
		return nil, why + ", and none of your computers has given it one"
	}
	return best, ""
}

// pageFile is the file name of the web client whose bundle is hash, nil
// when the hub has no such client or it has no such file. The first file
// is never one: it is served at / alone.
func (s *NetworkServer) pageFile(hash, name string) *bundleFile {
	if name == indexName {
		return nil
	}
	own, _ := s.ownClient()
	s.clients.mu.Lock()
	all := append(slices.Clone(s.clients.given), own)
	s.clients.mu.Unlock()
	for _, c := range all {
		if c != nil && c.b.Hash == hash {
			return c.b.files[name]
		}
	}
	return nil
}

// givePageClient keeps c, which a computer gave, when it is newer than
// what the hub has. It reports whether it kept it.
func (s *NetworkServer) givePageClient(c *pageClient) bool {
	s.clients.mu.Lock()
	defer s.clients.mu.Unlock()
	if !s.wantsLocked(c.version, c.b.Hash) {
		return false
	}
	s.clients.given = append(s.clients.given, c)
	if n := len(s.clients.given); n > mostPageClients {
		s.clients.given = slices.Delete(s.clients.given, 0, n-mostPageClients)
	}
	return true
}

// wantsLocked reports whether the hub wants a web client of the kakel
// version, whose bundle is hash: it has none as new. s.clients.mu is held.
func (s *NetworkServer) wantsLocked(version, hash string) bool {
	if !versionOK(version) {
		return false
	}
	if own := s.clients.own; own != nil && (own.b.Hash == hash || !newerVersion(version, own.version)) {
		return false
	}
	for _, c := range s.clients.given {
		if c.b.Hash == hash || !newerVersion(version, c.version) {
			return false
		}
	}
	return true
}

// newPageClient makes b, of the kakel version, a client for kakel's page.
func newPageClient(b *Bundle, version string) (*pageClient, error) {
	index, err := pageIndex(b)
	if err != nil {
		return nil, err
	}
	return &pageClient{b: b, version: version, index: index}, nil
}

// pageDir is where the files of the web client whose bundle is hash are,
// on kakel's page. The bundle's hash names each of its files, so what is
// there never changes, and a browser keeps it for good.
func pageDir(hash string) string { return "/c/" + hash + "/" }

// pageAttr is a file named in an attribute of the first file, as
// src="start.js".
var pageAttr = regexp.MustCompile(`\s(src|href)="([a-z0-9][a-z0-9_.-]*)"`)

// pageIndex is the bundle's index.html as kakel's page serves it: its
// files are at the bundle's own folder (pageDir), and each it names, and
// each its script loads, is checked by its hash before it runs. The hashes
// are in a meta tag, kakel-files, for the script that loads the client.
func pageIndex(b *Bundle) ([]byte, error) {
	page := b.files[indexName].data
	at := bytes.Index(bytes.ToLower(page), []byte("<head>"))
	if at < 0 {
		return nil, errors.New("has no <head> in its page")
	}
	at += len("<head>")
	sums := map[string]string{}
	for name, f := range b.files {
		if name != indexName {
			sums[name] = f.sri
		}
	}
	list, err := json.Marshal(sums)
	if err != nil {
		return nil, err
	}
	head := "\n<base href=\"" + pageDir(b.Hash) + "\">\n<meta name=\"kakel-files\" content=\"" + html.EscapeString(string(list)) + "\">"
	rest := pageAttr.ReplaceAllFunc(page[at:], func(m []byte) []byte {
		name := string(pageAttr.FindSubmatch(m)[2])
		if f := b.files[name]; f != nil && name != indexName {
			return append(slices.Clone(m), []byte(` integrity="`+f.sri+`"`)...)
		}
		return m
	})
	out := slices.Concat(page[:at], []byte(head), rest)
	return out, nil
}

// versionOK reports whether v is a released kakel's version, as v0.12.2 or
// v0.12.2-beta.35.
func versionOK(v string) bool {
	_, ok := versionParts(v)
	return ok
}

// versionParts are the numbers of a released version, and its pre-release
// after the dash, "" for none.
func versionParts(v string) (struct {
	nums [3]int
	pre  []string
}, bool) {
	var out struct {
		nums [3]int
		pre  []string
	}
	core, pre, hasPre := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	if !strings.HasPrefix(v, "v") {
		return out, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strconv.Itoa(n) != p {
			return out, false
		}
		out.nums[i] = n
	}
	if hasPre {
		if pre == "" {
			return out, false
		}
		out.pre = strings.Split(pre, ".")
	}
	return out, true
}

// newerVersion reports whether a is a newer kakel than b, as semantic
// versions are ordered. A version that is no release's is older than every
// release's, and newer than none.
func newerVersion(a, b string) bool {
	pa, okA := versionParts(a)
	pb, okB := versionParts(b)
	switch {
	case !okA:
		return false
	case !okB:
		return true
	}
	for i := range pa.nums {
		if pa.nums[i] != pb.nums[i] {
			return pa.nums[i] > pb.nums[i]
		}
	}
	switch {
	case len(pa.pre) == 0 || len(pb.pre) == 0:
		// A release is newer than its betas.
		return len(pa.pre) == 0 && len(pb.pre) > 0
	}
	for i := range min(len(pa.pre), len(pb.pre)) {
		x, y := pa.pre[i], pb.pre[i]
		if x == y {
			continue
		}
		nx, errX := strconv.Atoi(x)
		ny, errY := strconv.Atoi(y)
		switch {
		case errX == nil && errY == nil:
			return nx > ny
		case errX == nil:
			return false
		case errY == nil:
			return true
		}
		return x > y
	}
	return len(pa.pre) > len(pb.pre)
}

// serveBundle takes a computer's web client for kakel's page, PUT at
// bundle/<hash>?sig=…&version=…; HEAD asks whether the hub wants it, which
// it does when it has none as new.
func (s *NetworkServer) serveBundle(w http.ResponseWriter, r *http.Request, c caller, hash string) {
	if !allowed(w, r, http.MethodHead, http.MethodPut) {
		return
	}
	if !c.isDevice() {
		http.Error(w, "only a kakel in the network gives the hub a web client", http.StatusForbidden)
		return
	}
	if !isHash(hash) {
		http.Error(w, "a web client is known by its SHA-256", http.StatusBadRequest)
		return
	}
	version, sig := r.URL.Query().Get("version"), r.URL.Query().Get("sig")
	if !versionOK(version) {
		http.Error(w, "the hub takes the web client of a released kakel only, with its version", http.StatusBadRequest)
		return
	}
	s.ownClient()
	s.clients.mu.Lock()
	wants := s.wantsLocked(version, hash)
	s.clients.mu.Unlock()
	if !wants {
		// It has one as new: nothing is sent.
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method == http.MethodHead {
		http.Error(w, "the hub wants that web client", http.StatusNotFound)
		return
	}
	switch {
	case r.ContentLength <= 0:
		http.Error(w, "a web client is uploaded with its length", http.StatusLengthRequired)
		return
	case r.ContentLength > MaxBundle:
		http.Error(w, fmt.Sprintf("the hub takes a web client of %d bytes at most", MaxBundle), http.StatusRequestEntityTooLarge)
		return
	}
	zipped, err := readUpload(w, r)
	if err != nil {
		http.Error(w, "the web client did not arrive in full", http.StatusBadRequest)
		return
	}
	if BundleHash(zipped) != hash {
		http.Error(w, "the web client that arrived is another than was said", http.StatusBadRequest)
		return
	}
	who := c.device.ID
	b, err := OpenBundle(zipped)
	if err == nil && !b.signedWith(s.splice.key, sig) {
		err = errors.New(releasedOnly)
	}
	var pc *pageClient
	if err == nil {
		pc, err = newPageClient(b, version)
	}
	if err != nil {
		s.logf("hub: a web client for kakel's page from %s was turned away: %v", who, err)
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !s.givePageClient(pc) {
		w.WriteHeader(http.StatusOK)
		return
	}
	s.logf("hub: web client %s of kakel %s, %d bytes, from %s, for kakel's page", hash[:12], version, len(zipped), who)
	w.WriteHeader(http.StatusCreated)
}

// PutPageClient gives the hub this kakel's web client, of the kakel
// version, with the signature of its manifest as gunimsign writes it, for
// kakel's page on the phones. The hub takes it only when it has none as
// new: then nothing is sent but the question.
func (c *NetworkClient) PutPageClient(ctx context.Context, zipped []byte, sig, version string) error {
	door := netBundle + "/" + BundleHash(zipped) + "?" + url.Values{"sig": {strings.TrimSpace(sig)}, "version": {version}}.Encode()
	status, err := c.do(ctx, http.MethodHead, door, nil, nil)
	if err == nil && status == http.StatusOK {
		return nil
	}
	var st *NetStatusError
	if err != nil && (!errors.As(err, &st) || st.Status != http.StatusNotFound) {
		return err
	}
	_, err = c.do(ctx, http.MethodPut, door, zipped, nil)
	return err
}
