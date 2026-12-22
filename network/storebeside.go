package network

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/internal/newfile"
)

// Copies kept beside the copy held (review/secrets-versions.md, row 19). A
// synced secret is settled only by a kakel whose secrets are open, so a sync
// keeps each copy of one that comes here, and the kakel settles them at its
// next unlock. Each record has a file of its own:
//
//	beside/<id>.json  the copies that wait, and those settled already
//
// A copy settled already is not kept again when a hub offers it once more.

// dirBeside is the store's folder of copies kept beside.
const dirBeside = "beside"

// Limits of what is kept beside.
const (
	// mostBeside is how many copies of one record wait: of more, those at the
	// lowest revisions go first. One that came later was made on them, but
	// for a thief, who may write anything anyway.
	mostBeside = 32
	// mostSettled is how many settled copies of one record are known.
	mostSettled = 64
)

// besideFile is what beside/<id>.json holds.
type besideFile struct {
	Waiting []Sealed `json:"waiting,omitempty"`
	// Settled are the hashes of the copies settled, the newest last.
	Settled []string `json:"settled,omitempty"`
}

// settledName names a copy in besideFile.Settled.
func settledName(sl Sealed) string {
	sum := sha256.Sum256(slices.Concat([]byte(sl.ID), []byte{0}, sl.Sig))
	return hex.EncodeToString(sum[:16])
}

func (s *Store) besidePath(id string) string { return filepath.Join(s.dir, dirBeside, id+".json") }

// readBeside reads the file of id, empty when there is none.
func (s *Store) readBeside(id string) (besideFile, error) {
	var f besideFile
	raw, err := os.ReadFile(s.besidePath(id))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return f, fmt.Errorf("network: read the store: %w", err)
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		// Half a file is no file: what waited comes again from the hub.
		return besideFile{}, nil
	}
	return f, nil
}

// writeBeside writes the file of id, or removes it when it is empty.
func (s *Store) writeBeside(id string, f besideFile) error {
	if err := os.MkdirAll(filepath.Join(s.dir, dirBeside), 0o700); err != nil {
		return fmt.Errorf("network: make the store: %w", err)
	}
	if len(f.Waiting) == 0 && len(f.Settled) == 0 {
		if err := newfile.Remove(s.besidePath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("network: encode the store: %w", err)
	}
	return newfile.Replace(s.besidePath(id), raw, 0o600)
}

// PutBeside keeps sl beside the copy held, to be settled, and reports whether
// it wasn't kept already or settled before.
func (s *Store) PutBeside(sl Sealed) (bool, error) {
	if !ValidID(sl.ID) {
		return false, ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := false
	err := s.held(func() error {
		f, err := s.readBeside(sl.ID)
		if err != nil {
			return err
		}
		name := settledName(sl)
		if slices.Contains(f.Settled, name) || slices.ContainsFunc(f.Waiting, func(w Sealed) bool { return settledName(w) == name }) {
			return nil
		}
		f.Waiting = append(f.Waiting, sl.clone())
		if len(f.Waiting) > mostBeside {
			slices.SortStableFunc(f.Waiting, func(a, b Sealed) int { return cmp.Compare(a.Revision, b.Revision) })
			f.Waiting = f.Waiting[len(f.Waiting)-mostBeside:]
		}
		kept = true
		return s.writeBeside(sl.ID, f)
	})
	return kept, err
}

// Beside are the copies that wait to be settled, by record.
func (s *Store) Beside() (map[string][]Sealed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]Sealed{}
	err := s.held(func() error {
		es, err := os.ReadDir(filepath.Join(s.dir, dirBeside))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("network: read the store: %w", err)
		}
		for _, e := range es {
			id, ok := strings.CutSuffix(e.Name(), ".json")
			if !ok || !ValidID(id) {
				continue
			}
			f, err := s.readBeside(id)
			if err != nil {
				return err
			}
			for _, sl := range f.Waiting {
				if sl.ID == id {
					out[id] = append(out[id], sl.clone())
				}
			}
		}
		return nil
	})
	return out, err
}

// SettledBeside notes that the copies sls of the record id are settled: they
// wait no more, and aren't kept again when they come once more.
func (s *Store) SettledBeside(id string, sls []Sealed) error {
	if !ValidID(id) {
		return ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error {
		f, err := s.readBeside(id)
		if err != nil {
			return err
		}
		for _, sl := range sls {
			name := settledName(sl)
			f.Waiting = slices.DeleteFunc(f.Waiting, func(w Sealed) bool { return settledName(w) == name })
			if !slices.Contains(f.Settled, name) {
				f.Settled = append(f.Settled, name)
			}
		}
		f.Settled = f.Settled[max(0, len(f.Settled)-mostSettled):]
		return s.writeBeside(id, f)
	})
}

// BesideSettled reports whether sl was settled (SettledBeside).
func (s *Store) BesideSettled(sl Sealed) bool {
	if !ValidID(sl.ID) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.readBeside(sl.ID)
	return err == nil && slices.Contains(f.Settled, settledName(sl))
}

// BesideWaits reports whether a copy of the record id waits to be settled.
func (s *Store) BesideWaits(id string) bool {
	if !ValidID(id) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.readBeside(id)
	return err == nil && len(f.Waiting) > 0
}

// fileSecretsNotes is what a kakel notes of its synced secrets for itself
// alone (netmember): never sent, and read by no other kakel.
const fileSecretsNotes = "secrets-notes.json"

// SecretsNotes reads what PutSecretsNotes wrote, nil for nothing.
func (s *Store) SecretsNotes() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []byte
	err := s.held(func() error {
		raw, err := os.ReadFile(filepath.Join(s.dir, fileSecretsNotes))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("network: read the store: %w", err)
		}
		out = raw
		return nil
	})
	return out, err
}

// PutSecretsNotes keeps raw as the synced secrets' notes.
func (s *Store) PutSecretsNotes(raw []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return newfile.Replace(filepath.Join(s.dir, fileSecretsNotes), raw, 0o600) })
}

// fileSecretsUnread names the synced secrets a hub holds that this kakel
// couldn't take, as they are sealed with a data key it hasn't got: one from
// before it joined, until a kakel that has it seals them again with the newest.
const fileSecretsUnread = "secrets-unread.json"

// SecretsUnread reads what PutSecretsUnread wrote: by record, when it was first
// found unread here (Unix ms). Empty for none, and for a file that doesn't read.
func (s *Store) SecretsUnread() (map[string]int64, error) {
	raw, err := s.readSmall(fileSecretsUnread)
	if err != nil || raw == nil {
		return nil, err
	}
	var out map[string]int64
	if json.Unmarshal(raw, &out) != nil {
		// Written anew by the next sync.
		log.Printf("network: the note of the synced secrets that can't be read yet doesn't read, and is started anew")
		return nil, nil
	}
	return out, nil
}

// PutSecretsUnread keeps unread as the synced secrets that couldn't be taken
// (SecretsUnread).
func (s *Store) PutSecretsUnread(unread map[string]int64) error {
	raw, err := json.Marshal(unread)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return newfile.Replace(filepath.Join(s.dir, fileSecretsUnread), raw, 0o600) })
}

// readSmall reads the store's file name, nil for none.
func (s *Store) readSmall(name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []byte
	err := s.held(func() error {
		raw, err := os.ReadFile(filepath.Join(s.dir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("network: read the store: %w", err)
		}
		out = raw
		return nil
	})
	return out, err
}
