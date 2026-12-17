package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// NewMachineFolderID is an ID for a new machine folder.
func NewMachineFolderID() string { return "f-" + rand.Text()[:12] }

// NewMachineFolder makes a folder called Name with the ID ID inside the folder Parent, "" for the top, and puts
// Machines in it.
type NewMachineFolder struct {
	ID, Name, Parent string
	Machines         []machines.ID
}

// RenameMachineFolder calls the folder ID Name.
type RenameMachineFolder struct{ ID, Name string }

// MoveMachineFolder moves the folder ID into the folder Parent, "" for the top, before its folder Before, or after
// the rest when Before is "".
type MoveMachineFolder struct{ ID, Parent, Before string }

// RemoveMachineFolder removes the folder ID. What was in it moves up into the folder it was in.
type RemoveMachineFolder struct{ ID string }

// RestoreMachineFolder puts back a folder removed: Folder, before its folder Before, or after the rest when Before
// is "". The Folders and Machines that were in it go back into it where they are still where its removal left them,
// and it is shut again when Shut says so.
type RestoreMachineFolder struct {
	Folder   settings.MachineFolder
	Before   string
	Folders  []string
	Machines []machines.ID
	Shut     bool
}

// FileMachines puts the saved servers Machines in the folder Folder, or in none when Folder is "".
type FileMachines struct {
	Machines []machines.ID
	Folder   string
}

// SetMachineSize sets how the saved server Machine's card is drawn: settings.SizeSmall, settings.SizeFull, or "" to
// draw it small while it is only a jump host.
type SetMachineSize struct {
	Machine machines.ID
	Size    string
}

// ShutMachineFolder shuts the folder ID, or opens it when Shut is false.
type ShutMachineFolder struct {
	ID   string
	Shut bool
}

// PickMachinesView keeps Picked as what the Machines pane's rail shows.
type PickMachinesView struct{ Picked string }

// editMachineFolders changes the machine folders as edit says, saves them, and keeps what the file holds in the
// state.
func (a *app) editMachineFolders(edit func(f *settings.MachineFolders) error) error {
	if a.settings == nil {
		return errNoSettings
	}
	// The shared machines are filed by their records, never in
	// settings.json: put in for edit to see and move, and a move written
	// to the record.
	var moved map[string][]string
	err := a.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
		put := a.sharedIn(f)
		was := f.Clone()
		if err := edit(f); err != nil {
			return err
		}
		moved = a.sharedMoved(f, put, was)
		if len(moved) > 0 && !a.netAdmin() {
			return errSharedByAdmin
		}
		return nil
	})
	if err == nil {
		a.writeMoved(moved)
	}
	a.st.MachineFolders = a.foldersNow()
	return err
}

// unfileServer takes the saved server m out of its folder and forgets its card's size.
func (a *app) unfileServer(m machines.ID) error {
	if a.settings == nil {
		return nil
	}
	f := a.foldersNow()
	if _, in := f.In[string(m)]; !in && f.Size[string(m)] == "" {
		return nil
	}
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		delete(f.In, string(m))
		delete(f.Size, string(m))
		return nil
	})
}

// machineFolderName is name made fit for a folder in parent: trimmed, not empty, and not the name of another folder
// there than id.
func machineFolderName(f *settings.MachineFolders, id, parent, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("enter a name")
	}
	for _, d := range f.Folders {
		if d.ID != id && d.Parent == parent && strings.EqualFold(d.Name, name) {
			return "", fmt.Errorf("%s already exists", d.Name)
		}
	}
	return name, nil
}

// savedServers checks that each of ms is a saved server, which is all a folder holds.
func (a *app) savedServers(ms []machines.ID) error {
	for _, m := range ms {
		if !slices.ContainsFunc(a.st.Saved, func(h remote.Host) bool { return h.ID == string(m) }) {
			return fmt.Errorf("save %s first", a.machines.Name(m))
		}
	}
	return nil
}

func (a *app) newMachineFolder(in NewMachineFolder) error {
	err := a.makeMachineFolder(in)
	if err != nil {
		a.st.FolderRefused = in.ID
	}
	return err
}

func (a *app) makeMachineFolder(in NewMachineFolder) error {
	if err := a.savedServers(in.Machines); err != nil {
		return err
	}
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		if _, ok := f.Folder(in.ID); ok || in.ID == "" {
			return fmt.Errorf("folder %q already exists", in.ID)
		}
		if _, ok := f.Folder(in.Parent); in.Parent != "" && !ok {
			return errors.New("parent folder not found")
		}
		name, err := machineFolderName(f, in.ID, in.Parent, in.Name)
		if err != nil {
			return err
		}
		f.Folders = append(f.Folders, settings.MachineFolder{ID: in.ID, Name: name, Parent: in.Parent})
		file(f, in.Machines, in.ID)
		return nil
	})
}

func (a *app) renameMachineFolder(in RenameMachineFolder) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		i := slices.IndexFunc(f.Folders, func(d settings.MachineFolder) bool { return d.ID == in.ID })
		if i < 0 {
			return errors.New("folder not found")
		}
		name, err := machineFolderName(f, in.ID, f.Folders[i].Parent, in.Name)
		if err != nil {
			return err
		}
		f.Folders[i].Name = name
		return nil
	})
}

func (a *app) moveMachineFolder(in MoveMachineFolder) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		return moveFolder(f, in.ID, in.Parent, in.Before)
	})
}

// Apply moves the folder in f as in asks.
func (in MoveMachineFolder) Apply(f *settings.MachineFolders) error {
	return moveFolder(f, in.ID, in.Parent, in.Before)
}

// moveFolder moves the folder id into parent, before its folder before, or after the rest there when before is "".
func moveFolder(f *settings.MachineFolders, id, parent, before string) error {
	i := slices.IndexFunc(f.Folders, func(d settings.MachineFolder) bool { return d.ID == id })
	if i < 0 {
		return errors.New("folder not found")
	}
	if before == id {
		// Before itself: where it is.
		return nil
	}
	if _, ok := f.Folder(parent); parent != "" && !ok {
		return errors.New("parent folder not found")
	}
	if f.Within(parent, id) {
		return errors.New("a folder cannot contain itself")
	}
	d := f.Folders[i]
	if _, err := machineFolderName(f, id, parent, d.Name); err != nil {
		return err
	}
	d.Parent = parent
	f.Folders = slices.Delete(f.Folders, i, i+1)
	at := len(f.Folders)
	if before != "" {
		at = slices.IndexFunc(f.Folders, func(o settings.MachineFolder) bool {
			return o.ID == before && o.Parent == parent
		})
		if at < 0 {
			return errors.New("folder not found")
		}
	}
	f.Folders = slices.Insert(f.Folders, at, d)
	return nil
}

func (a *app) removeMachineFolder(in RemoveMachineFolder) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		return removeFolder(f, in.ID)
	})
}

// removeFolder removes the folder id. The folders in it take its place, in their order, and the servers in it go
// into the folder it was in.
func removeFolder(f *settings.MachineFolders, id string) error {
	gone, ok := f.Folder(id)
	if !ok {
		return errors.New("folder not found")
	}
	for _, d := range f.Folders {
		if d.Parent != id {
			continue
		}
		for _, o := range f.Folders {
			if o.ID != id && o.Parent == gone.Parent && strings.EqualFold(o.Name, d.Name) {
				return fmt.Errorf("%s already exists one level up", o.Name)
			}
		}
	}
	out := make([]settings.MachineFolder, 0, len(f.Folders))
	for _, d := range f.Folders {
		switch {
		case d.ID == id:
			for _, in := range f.Folders {
				if in.Parent == id {
					in.Parent = gone.Parent
					out = append(out, in)
				}
			}
		case d.Parent != id:
			out = append(out, d)
		}
	}
	f.Folders = out
	for server, in := range f.In {
		if in == id {
			if gone.Parent == "" {
				delete(f.In, server)
			} else {
				f.In[server] = gone.Parent
			}
		}
	}
	f.Shut = slices.DeleteFunc(f.Shut, func(s string) bool { return s == id })
	return nil
}

func (a *app) restoreMachineFolder(in RestoreMachineFolder) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		d := in.Folder
		if _, ok := f.Folder(d.ID); ok {
			return errors.New("folder already exists")
		}
		if _, ok := f.Folder(d.Parent); d.Parent != "" && !ok {
			d.Parent = ""
		}
		name, err := machineFolderName(f, d.ID, d.Parent, d.Name)
		if err != nil {
			return err
		}
		d.Name = name
		at := len(f.Folders)
		if i := slices.IndexFunc(f.Folders, func(o settings.MachineFolder) bool { return o.ID == in.Before }); i >= 0 {
			at = i
		}
		f.Folders = slices.Insert(f.Folders, at, d)
		for i, o := range f.Folders {
			if slices.Contains(in.Folders, o.ID) && o.Parent == d.Parent {
				f.Folders[i].Parent = d.ID
			}
		}
		for _, m := range in.Machines {
			if f.In[string(m)] == d.Parent {
				file(f, []machines.ID{m}, d.ID)
			}
		}
		if in.Shut {
			f.Shut = append(f.Shut, d.ID)
		}
		return nil
	})
}

func (a *app) fileMachines(in FileMachines) error {
	if err := a.savedServers(in.Machines); err != nil {
		return err
	}
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		if _, ok := f.Folder(in.Folder); in.Folder != "" && !ok {
			return errors.New("folder not found")
		}
		file(f, in.Machines, in.Folder)
		return nil
	})
}

// file puts the servers ms in the folder, or in none when folder is "".
func file(f *settings.MachineFolders, ms []machines.ID, folder string) {
	if len(ms) > 0 && folder != "" && f.In == nil {
		f.In = map[string]string{}
	}
	for _, m := range ms {
		if folder == "" {
			delete(f.In, string(m))
		} else {
			f.In[string(m)] = folder
		}
	}
}

func (a *app) setMachineSize(in SetMachineSize) error {
	if err := a.savedServers([]machines.ID{in.Machine}); err != nil {
		return err
	}
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		switch in.Size {
		case "":
			delete(f.Size, string(in.Machine))
		case settings.SizeSmall, settings.SizeFull:
			if f.Size == nil {
				f.Size = map[string]string{}
			}
			f.Size[string(in.Machine)] = in.Size
		default:
			return fmt.Errorf("%q is not a card size", in.Size)
		}
		return nil
	})
}

func (a *app) shutMachineFolder(in ShutMachineFolder) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		if _, ok := f.Folder(in.ID); !ok {
			return errors.New("folder not found")
		}
		f.Shut = slices.DeleteFunc(f.Shut, func(s string) bool { return s == in.ID })
		if in.Shut {
			f.Shut = append(f.Shut, in.ID)
		}
		return nil
	})
}

func (a *app) pickMachinesView(in PickMachinesView) error {
	return a.editMachineFolders(func(f *settings.MachineFolders) error {
		f.Picked = in.Picked
		return nil
	})
}
