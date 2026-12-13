package settings

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// MachineFolders is how the Machines pane files the saved servers: the folders, the folder each server is in, how
// big each server's card is, which folders are shut, and what the pane last showed.
type MachineFolders struct {
	// Folders are the folders, each sibling in the order the user gave it.
	Folders []MachineFolder `json:"folders,omitempty"`
	// In is the folder each saved server is in, by the server's ID. A server not in it is in no folder.
	In map[string]string `json:"in,omitempty"`
	// Size is how each saved server's card is drawn, by the server's ID: SizeSmall or SizeFull. A server not in it
	// is drawn small while it is only a jump host.
	Size map[string]string `json:"size,omitempty"`
	// Shut are the folders shut, by ID.
	Shut []string `json:"shut,omitempty"`
	// Picked is what the pane's rail last showed: a folder's ID, or one of the rail's own entries.
	Picked string `json:"picked,omitempty"`
}

// MachineFolder is one folder of saved servers. Parent is the ID of the folder it is in, "" for none.
type MachineFolder struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"`
}

// The sizes a saved server's card can be set to.
const (
	SizeSmall = "small"
	SizeFull  = "full"
)

// Clone is a copy of f that shares nothing with it.
func (f MachineFolders) Clone() MachineFolders {
	return MachineFolders{
		Folders: slices.Clone(f.Folders),
		In:      maps.Clone(f.In),
		Size:    maps.Clone(f.Size),
		Shut:    slices.Clone(f.Shut),
		Picked:  f.Picked,
	}
}

// Folder is the folder with id, and whether there is one.
func (f MachineFolders) Folder(id string) (MachineFolder, bool) {
	i := slices.IndexFunc(f.Folders, func(d MachineFolder) bool { return d.ID == id })
	if i < 0 {
		return MachineFolder{}, false
	}
	return f.Folders[i], true
}

// Within reports whether the folder id is the folder top or one inside it, at any depth.
func (f MachineFolders) Within(id, top string) bool {
	for range len(f.Folders) + 1 {
		if id == top {
			return true
		}
		d, ok := f.Folder(id)
		if !ok || d.Parent == "" {
			return false
		}
		id = d.Parent
	}
	return false
}

// MachineFolders is how the Machines pane files the saved servers.
func (s *Settings) MachineFolders() MachineFolders {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.MachineFolders.Clone()
}

// EditMachineFolders hands edit the folders as the file holds them now, and saves what it leaves, unless edit fails,
// the result does not check out, or the save fails. Nothing changes then, and the error is returned.
func (s *Settings) EditMachineFolders(edit func(f *MachineFolders) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	f := s.have.MachineFolders.Clone()
	if err := edit(&f); err != nil {
		return err
	}
	if err := checkMachineFolders(f); err != nil {
		return err
	}
	before := s.have
	s.have.MachineFolders = f
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// checkMachineFolders turns away folders that name nothing, are listed twice, are in a folder that is not there or
// inside themselves, and a server filed in a folder that is not there or set to a size that is not one.
func checkMachineFolders(f MachineFolders) error {
	ids := make(map[string]bool, len(f.Folders))
	for i, d := range f.Folders {
		switch {
		case d.ID == "":
			return fmt.Errorf("machine folder %d has no id", i+1)
		case strings.TrimSpace(d.Name) == "":
			return fmt.Errorf("machine folder %q has no name", d.ID)
		case ids[d.ID]:
			return fmt.Errorf("machine folder %q is in the list twice", d.ID)
		}
		ids[d.ID] = true
	}
	for _, d := range f.Folders {
		if d.Parent != "" && !ids[d.Parent] {
			return fmt.Errorf("machine folder %q is in %q, which is not there", d.Name, d.Parent)
		}
		// Up the parents, a folder must reach the top before it has passed every folder.
		at, steps := d.Parent, 0
		for at != "" {
			if at == d.ID || steps > len(f.Folders) {
				return fmt.Errorf("machine folder %q is inside itself", d.Name)
			}
			p, _ := f.Folder(at)
			at, steps = p.Parent, steps+1
		}
	}
	for server, folder := range f.In {
		if server == "" {
			return errors.New("a server with no id is in a machine folder")
		}
		if !ids[folder] {
			return fmt.Errorf("server %q is in machine folder %q, which is not there", server, folder)
		}
	}
	for server, size := range f.Size {
		if server == "" || (size != SizeSmall && size != SizeFull) {
			return fmt.Errorf("server %q has the card size %q, which is not one", server, size)
		}
	}
	for _, id := range f.Shut {
		if !ids[id] {
			return fmt.Errorf("machine folder %q is shut, and is not there", id)
		}
	}
	return nil
}
