package remote

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/marrasen/kakel/relay"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/jsoncheck"
)

// bookVersion is written into the file so a later shape can be told from
// this one.
//
// 2 added the id each server carries. A file of version 1 still loads,
// and is given ids as it does; the version went up so that an older
// kakel meeting the new field says the list is from a newer one,
// rather than calling it unreadable.
const bookVersion = 2

// BookFile is what the saved servers are kept in, in the directory conf
// gives kakel.
const BookFile = "servers.json"

// ErrUnsaveable is returned when the book cannot be written because it
// could not be read.
var ErrUnsaveable = errors.New("the server list could not be read, so it will not be written over")

// saved is the shape of the file.
type saved struct {
	Version int    `json:"version"`
	Servers []Host `json:"servers"`
}

// Book is the saved list of machines.
//
// A Book that could not be read refuses to save. A file nobody could
// parse is somebody's list of servers, and replacing it with an empty
// one loses it for good; the failure is reported and the user gets to
// repair the file.
//
// Every change re-reads the file first, so a second window's work is
// never written over by a list built from a stale read.
//
// A Book is safe to use from several goroutines.
type Book struct {
	path string

	mu    sync.Mutex
	hosts []Host

	// loadErr is why the file could not be read, and is what stops it
	// being written over.
	loadErr error

	// shared are the machines shared with the user's kakels, from the
	// network's store, never written to the file, and sharedTo what
	// writes a change to one of them there.
	shared   []Host
	sharedTo SharedWriter
	// shown are the machines the other kakels of the network show, each
	// reached through its kakel: found by ID, never by name, and never
	// changed here.
	shown []Host
}

// BookPath returns where the saved servers live.
func BookPath() (string, error) {
	dir, err := conf.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, BookFile), nil
}

// LoadBook reads the saved servers.
//
// It always returns a usable Book, and an error when the file could not
// be read. That book holds no servers and will not save, so a window can
// still open and connect to things typed by hand while the user is told
// what is wrong with their file.
//
// A file that is not there is not an error: it is what the first run
// looks like.
func LoadBook(path string) (*Book, error) {
	b := &Book{path: path}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b, b.rereadLocked()
}

// UnusableBook returns a book that holds nothing and will not save,
// because of err.
//
// It exists for a caller that could not work out where the file lives.
// Handing back a plain empty Book instead would give a window that
// silently offers to save servers it has nowhere to put.
func UnusableBook(err error) *Book {
	if err == nil {
		err = errors.New("the server list is unavailable")
	}
	return &Book{loadErr: err}
}

// Err returns why the book cannot be saved, or nil.
func (b *Book) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.loadErr
}

// Path returns the file the book is kept in.
func (b *Book) Path() string { return b.path }

// Reload reads the file again, for a user who has repaired it.
func (b *Book) Reload() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rereadLocked()
}

// Hosts returns the saved machines, by name. The slice is a copy, deep
// enough that a caller cannot change what is saved without saving it.
func (b *Book) Hosts() []Host {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.allLocked()
	sortHosts(all)
	return cloneHosts(all)
}

// Lookup returns the machine with a name, ignoring case so a name typed
// into the palette still finds it.
func (b *Book) Lookup(name string) (Host, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, ok := b.lookupLocked(name)
	return h.clone(), ok
}

// NameOf returns what the machine with an id is called now, and false
// when the list no longer has it.
func (b *Book) NameOf(id string) (string, bool) {
	if id == "" {
		return "", false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if h, ok := withID(b.everyLocked(), id); ok {
		return h.Name, true
	}
	return "", false
}

// LookupID returns the machine with an id.
func (b *Book) LookupID(id string) (Host, bool) {
	if id == "" {
		return Host{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	h, ok := withID(b.everyLocked(), id)
	return h.clone(), ok
}

// lookupLocked is the machine called name: one of this kakel's own
// first, then a shared one.
func (b *Book) lookupLocked(name string) (Host, bool) {
	for _, h := range b.allLocked() {
		if strings.EqualFold(h.Name, name) {
			return h, true
		}
	}
	return Host{}, false
}

// Put adds a machine or replaces the one with the same name, and saves.
//
// under is the name it is replacing, for a rename. An empty one means it
// is being added, and a name already taken is refused.
func (b *Book) Put(h Host, under string) error {
	h = h.tidy()
	if err := h.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// A shared machine is kept in the network's store, never the file.
	if under != "" {
		if i := slices.IndexFunc(b.shared, func(o Host) bool { return strings.EqualFold(o.Name, under) }); i >= 0 {
			return b.putSharedLocked(h, i)
		}
	}
	// The file first: another window may have changed it since this one
	// read it, and writing a list built from a stale read would throw
	// that work away.
	if err := b.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}

	at := -1
	if under != "" {
		for i, have := range b.hosts {
			if strings.EqualFold(have.Name, under) {
				at = i
				break
			}
		}
		if at < 0 {
			return fmt.Errorf("there is no saved server called %q", under)
		}
	}
	// A name already used by a different entry would give two servers
	// the same one, and Via names a server by its name. Two names that
	// reduce to the same command id are refused for the same reason: one
	// of the two would be unreachable from the menu and the palette.
	for i, have := range b.hosts {
		if i == at {
			continue
		}
		if err := nameClash(have, h); err != nil {
			return err
		}
	}
	for _, have := range b.shared {
		if err := nameClash(have, h); err != nil {
			return err
		}
	}
	// One of this kakel's own goes through one of this kakel's own: an
	// older kakel reading the file would refuse a route it can't
	// follow.
	if IsShared(h.Via) || IsKakelVia(h.Via) {
		return fmt.Errorf("%q is kept on this computer only, so it can't be reached through a machine shared with your computers; share it too", h.Name)
	}

	// The id is the book's to give, not the caller's: one kept across
	// an edit is what lets the window tell a renamed machine from a new
	// one under the name it gave up.
	if at >= 0 {
		h.ID = b.hosts[at].ID
	} else {
		h.ID = newID(b.hosts)
	}

	// A rename needs nothing from the servers reached through this one:
	// they name it by its id, which the rename keeps.
	before := cloneHosts(b.hosts)
	if at >= 0 {
		b.hosts[at] = h
	} else {
		b.hosts = append(b.hosts, h)
	}
	resolveVia(b.hosts)
	// Checked after the change, not before: a rename can take away the
	// very name a route was pointing at, and a check run first would
	// have approved it.
	if err := checkRoutes(b.hosts); err != nil {
		b.hosts = before
		return err
	}
	sortHosts(b.hosts)
	return b.applyLocked(before)
}

// Remove takes a machine out of the list and saves.
func (b *Book) Remove(name string) error {
	return b.remove(func(h Host) bool { return strings.EqualFold(h.Name, name) }, fmt.Sprintf("%q", name))
}

// RemoveID takes the machine with an id out of the list and saves.
func (b *Book) RemoveID(id string) error {
	return b.remove(func(h Host) bool { return id != "" && h.ID == id }, "with that id")
}

// remove takes the machine is picks out of the list and saves; said
// says which it was, for when there is none.
func (b *Book) remove(is func(Host) bool, said string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	// A shared machine is kept in the network's store, never the file.
	if i := slices.IndexFunc(b.shared, is); i >= 0 && !slices.ContainsFunc(b.hosts, is) {
		return b.removeSharedLocked(i)
	}
	if err := b.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}

	at := slices.IndexFunc(b.hosts, is)
	if at < 0 {
		return fmt.Errorf("there is no saved server %s", said)
	}
	for _, h := range b.allLocked() {
		if h.Via == b.hosts[at].ID {
			return fmt.Errorf("%q is reached through %q, so %q has to stay",
				h.Name, b.hosts[at].Name, b.hosts[at].Name)
		}
	}

	before := cloneHosts(b.hosts)
	b.hosts = slices.Delete(b.hosts, at, at+1)
	return b.applyLocked(before)
}

// applyLocked writes the changed list out, and puts back what was there
// if it will not save. One of these rather than one per change: a window
// showing servers that are saved nowhere is worse than a change that
// did not happen.
func (b *Book) applyLocked(before []Host) error {
	if err := b.saveLocked(); err != nil {
		b.hosts = before
		return err
	}
	return nil
}

// Route returns the machines to connect to in order to reach one: the
// far end last, and whatever it is reached through before it.
func (b *Book) Route(name string) ([]Host, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	h, ok := b.lookupLocked(name)
	if !ok {
		return nil, fmt.Errorf("there is no saved server called %q", name)
	}
	return b.routeLocked(h)
}

// RouteID is Route for the machine with an id.
func (b *Book) RouteID(id string) ([]Host, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	h, ok := withID(b.everyLocked(), id)
	if !ok || id == "" {
		return nil, errors.New("that server is not in the server list any more")
	}
	return b.routeLocked(h)
}

// routeLocked is the route to h.
func (b *Book) routeLocked(h Host) ([]Host, error) {
	name := h.Name
	var route []Host
	seen := map[string]bool{}
	for {
		if seen[h.ID] {
			return nil, fmt.Errorf("the route to %q goes round in a circle", name)
		}
		seen[h.ID] = true
		route = append(route, h.clone())
		if h.Via == "" {
			break
		}
		next, ok := viaHost(b.allLocked(), h.Via)
		if !ok {
			return nil, fmt.Errorf("the server %q is reached through is not saved", route[len(route)-1].Name)
		}
		if next.Window && h.Window {
			return nil, fmt.Errorf("%q is reached through %q, and one kakel is not reached through another", route[len(route)-1].Name, next.Name)
		}
		h = next
	}
	slices.Reverse(route)
	return route, nil
}

// withID is the server in a list with an id.
func withID(hosts []Host, id string) (Host, bool) {
	for _, h := range hosts {
		if h.ID == id {
			return h, true
		}
	}
	return Host{}, false
}

// resolveVia turns a jump host named by its name into the id of the
// server with that name, for a list saved before servers had ids or
// edited by hand.
//
// An id is taken first: an id that is also somebody's name is the id.
// One that is neither is left for checkRoutes to report.
func resolveVia(hosts []Host) {
	for i := range hosts {
		via := hosts[i].Via
		if via == "" {
			continue
		}
		if _, ok := withID(hosts, via); ok {
			continue
		}
		for _, h := range hosts {
			if strings.EqualFold(h.Name, via) {
				hosts[i].Via = h.ID
				break
			}
		}
	}
}

// rereadLocked reads the file into the book, replacing what it holds.
//
// A file that is not there leaves an empty list and no error: that is
// what the first run looks like, and also what it looks like after the
// user deletes it.
func (b *Book) rereadLocked() error {
	if b.path == "" {
		// Nothing was ever read, so there is nothing to reread. A book
		// built by UnusableBook keeps the reason it is unusable.
		if b.loadErr == nil {
			b.loadErr = errors.New("remote: nowhere to keep the server list")
		}
		return b.loadErr
	}

	hosts, err := readBook(b.path)
	if err != nil {
		b.loadErr = err
		b.hosts = nil
		return err
	}
	b.loadErr = nil
	b.hosts = hosts
	return nil
}

// readBook parses the file, or says why it could not.
func readBook(path string) ([]Host, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("remote: read the server list %s: %w", path, err)
	}

	// A key written twice is not a list to guess at: Go's decoder keeps
	// the last one, so a file holding "servers" twice would quietly
	// become whichever came second -- and the next save would make that
	// permanent.
	if err := jsoncheck.NoRepeatedKeys(raw); err != nil {
		return nil, fmt.Errorf("remote: the server list %s: %w", path, err)
	}

	// The version before the rest, or a list written by a newer kakel
	// that also added a field is turned away for the field instead, in
	// the decoder's words rather than in words the user can act on.
	var version struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &version); err != nil {
		return nil, fmt.Errorf("remote: the server list %s is not readable: %w", path, err)
	}
	switch {
	case version.Version > bookVersion:
		return nil, fmt.Errorf(
			"remote: the server list %s was written by a newer kakel (version %d)",
			path, version.Version)
	case version.Version < 1:
		// Covers a file of "null" or "{}" as well as one written with no
		// version at all: none of them is a list this can safely replace.
		return nil, fmt.Errorf("remote: the server list %s has no version number", path)
	}

	var file saved
	dec := json.NewDecoder(bytes.NewReader(raw))
	// Nothing is dropped on the way through. A field this build does not
	// know about belongs to somebody, and writing the file back without
	// it would delete it.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("remote: the server list %s is not readable: %w", path, err)
	}
	if err := endOfFile(dec); err != nil {
		return nil, fmt.Errorf("remote: the server list %s: %w", path, err)
	}

	for i, h := range file.Servers {
		if err := h.Validate(); err != nil {
			return nil, fmt.Errorf("remote: the server list %s: server %d: %w", path, i+1, err)
		}
	}
	if name, dup := firstDuplicate(file.Servers); dup {
		return nil, fmt.Errorf("remote: the server list %s names %q twice", path, name)
	}
	if first, second, addr, dup := firstSharedServeAddr(file.Servers); dup {
		return nil, fmt.Errorf(
			"remote: the server list %s saves %q and %q as the kakel at %s",
			path, first, second, relay.Shown(addr))
	}
	sortHosts(file.Servers)
	giveIDs(file.Servers)
	resolveVia(file.Servers)
	// Checked on the way in as well as on the way out, or a file with a
	// broken route would load clean and then refuse every later change
	// for a reason the user never touched.
	if err := checkRoutes(file.Servers); err != nil {
		return nil, fmt.Errorf("remote: the server list %s: %w", path, err)
	}
	return file.Servers, nil
}

// giveIDs gives an id to each server that has none, and a fresh one to
// a server whose id another one already has.
//
// A list written before servers had ids has none, and one copied by
// hand can have one twice. The ids given are worked out from the list
// rather than drawn at random, so two windows reading the same file
// give the same ones: the file is not written until something changes,
// and until then each window has only its own reading to go by.
//
// In the order the book keeps, which is the one readBook has just put
// the list in, so which of two servers keeps a shared id does not
// depend on how the file happened to be written.
func giveIDs(hosts []Host) {
	taken := make(map[string]bool, len(hosts))
	var missing []int
	for i, h := range hosts {
		if h.ID == "" || taken[h.ID] {
			missing = append(missing, i)
			continue
		}
		taken[h.ID] = true
	}
	for _, i := range missing {
		for n := 0; ; n++ {
			id := derivedID(hosts[i].Name, n)
			if !taken[id] {
				hosts[i].ID = id
				taken[id] = true
				break
			}
		}
	}
}

// derivedID is the id a server without one is given: the same for the
// same name every time the file is read, and a different one for each
// try at a name whose first one is taken.
func derivedID(name string, try int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "gridterm server\x00%s\x00%d", strings.ToLower(name), try))
	return hex.EncodeToString(sum[:8])
}

// QuickID is an id for a connection made without a saved server, which
// no saved server has, nor can: theirs are hex alone.
func QuickID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return "quick-" + hex.EncodeToString(raw[:])
}

// newID is an id for a server being added, and one none of hosts has.
func newID(hosts []Host) string {
	for {
		var raw [8]byte
		// crypto/rand does not fail: it crashes the program rather than
		// hand back less than was asked for.
		_, _ = rand.Read(raw[:])
		id := hex.EncodeToString(raw[:])
		if !slices.ContainsFunc(hosts, func(h Host) bool { return h.ID == id }) {
			return id
		}
	}
}

// endOfFile reports anything after the value that was decoded.
func endOfFile(dec *json.Decoder) error {
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("there is more in the file than one server list")
	}
	return nil
}

// checkRoutes reports a Via that names nothing, or that goes round in a
// circle. Either would be found only when somebody tried to connect.
func checkRoutes(hosts []Host) error { return checkRoutesBy(hosts, withID) }

// checkRoutesBy is checkRoutes with find to look up the machine a Via
// names.
func checkRoutesBy(hosts []Host, find func(hosts []Host, id string) (Host, bool)) error {
	for _, start := range hosts {
		seen := map[string]bool{}
		for h := start; ; {
			if seen[h.ID] {
				return fmt.Errorf("the route to %q goes round in a circle", start.Name)
			}
			seen[h.ID] = true
			if h.Via == "" {
				break
			}
			next, ok := find(hosts, h.Via)
			if !ok {
				return fmt.Errorf("there is no saved server called %q to reach %q through",
					h.Via, start.Name)
			}
			if next.Window && h.Window {
				return fmt.Errorf("%q is reached through %q, and one kakel is not reached through another",
					h.Name, next.Name)
			}
			h = next
		}
	}
	return nil
}

// saveLocked writes the list out.
//
// Through a temporary file in the same directory and a rename, so a
// crash or a full disk leaves the old list where it was rather than half
// of the new one.
func (b *Book) saveLocked() error {
	if b.loadErr != nil {
		// The one place the rule lives, so a mutator added later cannot
		// forget it.
		return fmt.Errorf("%w: %w", ErrUnsaveable, b.loadErr)
	}
	if b.path == "" {
		return errors.New("remote: nowhere to save the server list")
	}
	// Nothing is written that cannot be read back. A list this refuses
	// to load is a list the user cannot repair from inside kakel:
	// every later change rereads the file first and fails on the same
	// thing, so one bad write locks them out of their own servers for
	// good.
	if err := readableBack(b.hosts); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(saved{Version: bookVersion, Servers: b.hosts}, "", "  ")
	if err != nil {
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	raw = append(raw, '\n')

	// The file the path really names. A rename replaces a link rather
	// than what it points at, so a config file linked in from somewhere
	// else would be quietly detached and stop being updated.
	// Only "it is not there" means there is no link to follow, which is
	// what the first save meets. Any other failure -- a directory part
	// way along that cannot be read -- would otherwise fall back to the
	// original path and replace the link this is written to follow.
	path, err := filepath.EvalSymlinks(b.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		path = b.path
	case err != nil:
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	// Flushed before the rename, or a crash can leave the new name
	// pointing at an empty file.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("remote: write the server list %s: %w", b.path, err)
	}
	return nil
}

// readableBack reports why a list could not be loaded again, or nil.
//
// The same checks readBook makes, run before the file is written. They
// are cheap, and the alternative is a file kakel wrote and kakel
// will not read.
func readableBack(hosts []Host) error {
	for i, h := range hosts {
		if err := h.Validate(); err != nil {
			return fmt.Errorf("remote: will not write the server list: server %d: %w", i+1, err)
		}
	}
	if name, dup := firstDuplicate(hosts); dup {
		return fmt.Errorf("remote: will not write the server list: it names %q twice", name)
	}
	if first, second, addr, dup := firstSharedServeAddr(hosts); dup {
		return fmt.Errorf(
			"remote: will not write the server list: it saves %q and %q as the kakel at %s",
			first, second, relay.Shown(addr))
	}
	if err := checkRoutes(hosts); err != nil {
		return fmt.Errorf("remote: will not write the server list: %w", err)
	}
	return nil
}

// firstDuplicate returns a name used twice, ignoring case.
func firstDuplicate(hosts []Host) (string, bool) {
	seen := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		key := strings.ToLower(h.Name)
		if seen[key] {
			return h.Name, true
		}
		seen[key] = true
	}
	return "", false
}

// firstSharedServeAddr returns two saved windows serving at one
// address, and that address.
//
// One window is one connection, held under the name the list gives its
// address, so two names for one address would leave one of them naming
// a connection it cannot reach.
func firstSharedServeAddr(hosts []Host) (first, second, addr string, shared bool) {
	seen := make(map[string]string, len(hosts))
	for _, h := range hosts {
		if !h.Window {
			continue
		}
		at := strings.ToLower(h.ServeAddr())
		if was, have := seen[at]; have {
			return was, h.Name, h.ServeAddr(), true
		}
		seen[at] = h.Name
	}
	return "", "", "", false
}

// sortHosts puts the list in the order a user reads it, so the file and
// the menu do not shuffle between runs.
func sortHosts(hosts []Host) {
	slices.SortFunc(hosts, func(a, b Host) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// cloneHosts copies a list deeply enough that nothing handed out shares
// a slice with what is saved.
func cloneHosts(hosts []Host) []Host {
	out := make([]Host, len(hosts))
	for i, h := range hosts {
		out[i] = h.clone()
	}
	return out
}

// Names is what the saved machines are called, in the order the book
// holds them.
//
// A caller that only wants the names asks for these rather than for
// Hosts: a Host carries its key files, and cloning those to read a name
// off is work for nothing.
func (b *Book) Names() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.allLocked()
	sortHosts(all)
	out := make([]string, 0, len(all))
	for _, h := range all {
		out = append(out, h.Name)
	}
	return out
}

// Kind is what a Book holds under a name, without the key files a Host
// carries.
type Kind struct {
	// Name is the book's own spelling of the name, which can differ in
	// case from the name asked about.
	Name string

	// Window says the machine is another kakel, and Serve is where
	// that one serves.
	Window bool
	Serve  string
}

// Kind says what the book holds under a name, ignoring case the way
// Lookup does.
//
// A caller that only wants these asks for them rather than for the Host:
// this is asked for every row of every frame, and cloning a machine and
// its key files to read one flag off it is work for nothing.
func (b *Book) Kind(name string) (Kind, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, ok := b.lookupLocked(name)
	if !ok {
		return Kind{}, false
	}
	k := Kind{Name: h.Name, Window: h.Window}
	if h.Window {
		k.Serve = h.ServeAddr()
	}
	return k, true
}
