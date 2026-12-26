package netmember

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/marrasen/kakel/network"
)

// Setting a network aside: its folder can't be read, and perhaps never will, as
// its keys are lost or its files damaged. The folder is moved, with that of the
// hub that this kakel ran, into one beside them, and nothing is deleted: the keys
// may come back. Until then this kakel is in no network, and can make, join or
// recover one.
//
// The two moves are noted on disk first (asideFile). A kakel that stops in
// between finishes them as it starts (MendAside), so this computer is never left
// with a network whose hub's folder is gone, nor with a hub of no network.

// asideFile notes a set-aside under way, in root.
const asideFile = "network-aside.json"

// asideNote is asideFile. Its paths are under root, with slashes.
type asideNote struct {
	To    string      `json:"to"`
	Moves []asideMove `json:"moves"`
}

// asideMove is one folder to move.
type asideMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// AsideLook is what SetAside moves.
type AsideLook struct {
	// Dir is the network's folder, "" for none.
	Dir string
	// Rescue says that it is of a recovery that was signed, and isn't in its place
	// as a network yet.
	Rescue bool
	// Sheet says that nobody said that they have its newest recovery sheet on
	// paper: the folder has the only one.
	Sheet bool
}

// LookAside is what there is under root to set aside: the network, or else the
// recovery signed.
func LookAside(root string) AsideLook {
	var l AsideLook
	if l.Dir, _ = networkDir(root); l.Dir == "" && HowRescue(root) > RescueUnsigned {
		l.Dir, l.Rescue = rescueDir(root), true
	}
	if l.Dir != "" {
		_, err := os.Stat(filepath.Join(l.Dir, codeFile))
		l.Sheet = err == nil
	}
	return l
}

// AsideTo is a folder under root, not there yet, to set a network aside in now.
func AsideTo(root string, now time.Time) string {
	at := filepath.Join(root, "network-aside-"+now.Format("20060102-150405"))
	for i, to := 2, at; ; i++ {
		if !there(to) {
			return to
		}
		to = at + "-" + strconv.Itoa(i)
	}
}

// SetAside moves the network's folder under root, or that of a recovery signed
// (LookAside), into the folder to, which AsideTo gave, and the folder hub beside
// it, "" for none. Either both are moved, or neither is.
func SetAside(root, to, hub string) error {
	if _, err := MendAside(root); err != nil {
		return err
	}
	l := LookAside(root)
	if l.Dir == "" {
		return errors.New("there is no network here to set aside")
	}
	name, err := filepath.Rel(root, to)
	if err != nil {
		return err
	}
	n := asideNote{To: filepath.ToSlash(name)}
	for _, dir := range []string{l.Dir, hub} {
		if dir == "" || !there(dir) {
			continue
		}
		from, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		n.Moves = append(n.Moves, asideMove{From: filepath.ToSlash(from), To: filepath.ToSlash(filepath.Join(name, from))})
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := writeWhole(filepath.Join(root, asideFile), b); err != nil {
		return fmt.Errorf("couldn't note what is moved: %w", err)
	}
	return n.finish(root)
}

// MendAside finishes a set-aside that kakel stopped in the middle of, and returns
// the folder that the network is in then, "" when there was nothing to finish. It
// goes before whatever looks for a network here. When it can't be finished, the
// network is put back, and the error says why.
func MendAside(root string) (to string, err error) {
	path := filepath.Join(root, asideFile)
	b, err := readShared(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var n asideNote
	if err := json.Unmarshal(b, &n); err != nil {
		log.Printf("network: %s is damaged, and is removed: %v", path, err)
		return "", os.Remove(path)
	}
	for _, mv := range n.Moves {
		if there(mv.to(root)) {
			if err := n.finish(root); err != nil {
				return "", err
			}
			return filepath.Join(root, filepath.FromSlash(n.To)), nil
		}
	}
	// Stopped before anything was moved.
	return "", n.end(root)
}

func (mv asideMove) from(root string) string { return filepath.Join(root, filepath.FromSlash(mv.From)) }
func (mv asideMove) to(root string) string   { return filepath.Join(root, filepath.FromSlash(mv.To)) }

// finish does the moves not done yet. When one can't be done, those done are
// undone.
func (n asideNote) finish(root string) error {
	for i, mv := range n.Moves {
		from, to := mv.from(root), mv.to(root)
		if there(to) || !there(from) {
			continue
		}
		err := os.MkdirAll(filepath.Dir(to), 0o700)
		if err == nil {
			err = moveSoon(from, to)
		}
		if err == nil {
			continue
		}
		err = fmt.Errorf("%s couldn't be moved: %w", from, err)
		for _, done := range n.Moves[:i] {
			if !there(done.to(root)) {
				continue
			}
			if back := moveSoon(done.to(root), done.from(root)); back != nil {
				// What is noted stays, and it is tried again.
				return fmt.Errorf("%w. And %s couldn't be put back: %w", err, done.from(root), back)
			}
		}
		err = fmt.Errorf("%w. Nothing is moved", err)
		return errors.Join(err, n.end(root))
	}
	return n.end(root)
}

// end removes the note, and the folders made that nothing is in.
func (n asideNote) end(root string) error {
	for _, mv := range n.Moves {
		_ = os.Remove(filepath.Dir(mv.to(root)))
	}
	_ = os.Remove(filepath.Join(root, filepath.FromSlash(n.To)))
	if err := os.Remove(filepath.Join(root, asideFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// there reports whether something is at path, or may be.
func there(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// moveSoon moves the folder from to to, tried again for a moment: on Windows a
// program that reads a file in it, as one that looks for viruses, holds it.
func moveSoon(from, to string) error {
	err := moveFolder(from, to)
	for try := 0; err != nil && try < 5; try++ {
		time.Sleep(50 * time.Millisecond)
		err = moveFolder(from, to)
	}
	return err
}

// networkDir is the folder of the network under root, "" for none. With an error
// it is one that can't be looked at.
func networkDir(root string) (string, error) {
	entries, err := os.ReadDir(Base(root))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return Base(root), err
	}
	for _, e := range entries {
		if !e.IsDir() || !network.ValidID(e.Name()) {
			continue
		}
		dir := filepath.Join(Base(root), e.Name())
		if _, err := os.Stat(filepath.Join(dir, memberFile)); !errors.Is(err, fs.ErrNotExist) {
			return dir, err
		}
	}
	return "", nil
}
