package app

import (
	"fmt"
	"log"
	"maps"
	"slices"

	jsonv2 "encoding/json/v2"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// What a shared machine keeps besides its address (#353, review S1 and
// S3). Where its files open, its locations and their order are in its
// record, shared with every kakel, as the plan says. The shell its new
// terminal runs is this kakel's own choice, kept in here.json. None of
// them is in settings.json under a shared ID: an older kakel refuses the
// whole file over a shell it can't find among the profiles there, and
// settings.json roams between Windows machines. What a kakel before
// this wrote there is moved out once the shared machines are read
// (netMoveOut).

// sharedFiles is what the shared machines' records say of their files,
// for the file manager's goroutines, which can't read a.netsh.
type sharedFiles struct {
	// ids are the shared machines, by ID.
	ids map[string]bool
	// def is where each one's files open, locs their locations, Machine
	// set, and order the order of each one's places.
	def   map[string]string
	locs  []settings.Favourite
	order map[string][]string
	// fixed says this kakel may not change them: it is no laptop or
	// desktop, so their places don't move.
	fixed bool
}

// placesFixed says whether the places of machine id stay where they
// are here: a shared machine's, on a kakel that may not change it.
// Safe on any goroutine.
func (a *app) placesFixed(id string) bool {
	f := a.netsh.files.Load()
	return f != nil && f.fixed && f.ids[id]
}

// netFilesPublish takes what the records say of the shared machines'
// files into a.netsh.files, for any goroutine to read.
func (a *app) netFilesPublish() {
	f := &sharedFiles{ids: map[string]bool{}, def: map[string]string{}, order: map[string][]string{}, fixed: !a.netAdmin()}
	for _, id := range slices.Sorted(maps.Keys(a.netsh.machines)) {
		b := a.netsh.machines[id].Body
		f.ids[id] = true
		if b.FilesDefault != "" {
			f.def[id] = b.FilesDefault
		}
		if len(b.LocationOrder) > 0 {
			f.order[id] = slices.Clone(b.LocationOrder)
		}
		for _, l := range b.Locations {
			l.Machine = id
			f.locs = append(f.locs, l)
		}
	}
	a.netsh.files.Store(f)
}

// filesDefaultNow is where each machine's files open: settings.json's,
// and for each shared machine its record's. Safe on any goroutine.
func (a *app) filesDefaultNow() map[string]string {
	out := map[string]string{}
	if a.settings != nil {
		out = a.settings.FilesDefault()
		if out == nil {
			out = map[string]string{}
		}
	}
	if f := a.netsh.files.Load(); f != nil {
		maps.Copy(out, f.def)
	}
	return out
}

// locationsNow are the locations of every machine: settings.json's, and
// each shared machine's from its record. One a kakel before this left in
// settings.json for a shared machine still shows, after the record's.
// Safe on any goroutine.
func (a *app) locationsNow() []settings.Favourite {
	var kept []settings.Favourite
	if a.settings != nil {
		kept = a.settings.Locations()
	}
	f := a.netsh.files.Load()
	if f == nil {
		return kept
	}
	out := slices.Clone(f.locs)
	for _, l := range kept {
		if f.ids[l.Machine] && slices.ContainsFunc(out, func(o settings.Favourite) bool { return o.Machine == l.Machine && o.Path == l.Path }) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// locationOrderNow is the order of each machine's places: settings.json's,
// and for each shared machine its record's. Safe on any goroutine.
func (a *app) locationOrderNow() map[string][]string {
	out := map[string][]string{}
	if a.settings != nil {
		out = a.settings.LocationOrder()
	}
	if f := a.netsh.files.Load(); f != nil {
		for id, o := range f.order {
			out[id] = slices.Clone(o)
		}
	}
	return out
}

// serverShellsNow is the profile each saved server's new terminal runs:
// settings.json's, and for each shared machine this kakel's choice in
// here.json.
func (a *app) serverShellsNow() map[string]string {
	out := map[string]string{}
	if a.settings != nil {
		out = a.settings.ServerShells()
		if out == nil {
			out = map[string]string{}
		}
	}
	for id := range a.netsh.machines {
		if sh := a.netsh.here.Machines[id].Shell; sh != "" {
			out[id] = sh
		}
	}
	return out
}

// sharedOf is the shared machine id, when it is one this kakel has read.
func (a *app) sharedOf(id string) (sharedMachine, bool) {
	if !remote.IsShared(id) {
		return sharedMachine{}, false
	}
	sm, ok := a.netsh.machines[id]
	return sm, ok
}

// putServerShell has the saved server id's new terminal run the profile
// profile, "" for the account's own shell: for a shared machine in
// here.json, otherwise in settings.json.
func (a *app) putServerShell(id, profile string) error {
	if a.settings == nil {
		return errNoSettings
	}
	if _, ok := a.sharedOf(id); !ok {
		if remote.IsShared(id) {
			// Never in settings.json: an older kakel refuses the whole
			// file over a shared machine's shell. One not read yet, or
			// shared no longer, has nowhere to keep it.
			err := fmt.Errorf("%s is not among the machines shared with your computers here, so its shell can't be kept", id)
			log.Printf("network: keep the shell of a shared machine: %v", err)
			return err
		}
		err := a.settings.PutServerShell(id, profile)
		a.st.ServerShells = a.serverShellsNow()
		return err
	}
	a.netshReady()
	was, had := a.netsh.here.Machines[id]
	now := was
	now.Shell = profile
	a.putHere(id, now)
	if err := a.saveHere(); err != nil {
		if had {
			a.netsh.here.Machines[id] = was
		} else {
			delete(a.netsh.here.Machines, id)
		}
		return err
	}
	// One a kakel before this left in settings.json goes.
	if a.settings.ServerShell(id) != "" {
		if err := a.settings.PutServerShell(id, ""); err != nil {
			log.Printf("network: take the shell of a shared machine out of settings.json: %v", err)
		}
	}
	a.st.ServerShells = a.serverShellsNow()
	return nil
}

// putHere keeps h for the shared machine id in a.netsh.here, or forgets
// it when it keeps nothing.
func (a *app) putHere(id string, h hereMachine) {
	if h.KeysOff == 0 {
		h.KeysOff = a.netsh.here.Machines[id].KeysOff
	}
	if len(h.Identities) == 0 && !h.ForwardAgent && h.Shell == "" && h.KeysOff == 0 {
		delete(a.netsh.here.Machines, id)
		return
	}
	a.netsh.here.Machines[id] = h
}

// editSharedFiles changes the record of the shared machine sm as edit
// says and writes it, on an admin kakel only.
func (a *app) editSharedFiles(sm sharedMachine, what string, edit func(b *sharedBody)) error {
	if !a.netAdmin() {
		return errSharedByAdmin
	}
	edit(&sm.Body)
	a.netsh.machines[sm.ID] = sm
	a.netWriteMachine(sm, what)
	a.netFilesPublish()
	return nil
}

// putFilesDefault makes key the folder machine id's files open at: for
// a shared machine in its record, otherwise in settings.json.
func (a *app) putFilesDefault(id, key string) error {
	if a.settings == nil {
		return errNoSettings
	}
	sm, ok := a.sharedOf(id)
	if !ok {
		err := a.settings.PutFilesDefault(id, key)
		a.st.FilesDefault = a.filesDefaultNow()
		return err
	}
	err := a.editSharedFiles(sm, "keep where the files of "+sm.Body.Name+" open", func(b *sharedBody) { b.FilesDefault = key })
	a.st.FilesDefault = a.filesDefaultNow()
	return err
}

// putLocationOrder keeps keys as the order of machine id's places: for
// a shared machine in its record, otherwise in settings.json.
func (a *app) putLocationOrder(id string, keys []string) error {
	if a.settings == nil {
		return errNoSettings
	}
	sm, ok := a.sharedOf(id)
	if !ok {
		return a.settings.PutLocationOrder(id, keys)
	}
	return a.editSharedFiles(sm, "keep the order of the folders of "+sm.Body.Name, func(b *sharedBody) { b.LocationOrder = slices.Clone(keys) })
}

// editLocations hands edit the locations of every machine, as
// locationsNow, and keeps what it returns: a shared machine's in its
// record, written only where they changed, and the rest in
// settings.json.
func (a *app) editLocations(edit func([]settings.Favourite) ([]settings.Favourite, error)) error {
	if a.settings == nil {
		return errNoSettings
	}
	was := a.locationsNow()
	now, err := edit(slices.Clone(was))
	if err != nil {
		return err
	}
	of := func(l []settings.Favourite, id string) []settings.Favourite {
		var out []settings.Favourite
		for _, f := range l {
			if f.Machine == id {
				f.Machine = ""
				out = append(out, f)
			}
		}
		return out
	}
	var changed []sharedMachine
	for _, id := range slices.Sorted(maps.Keys(a.netsh.machines)) {
		if !slices.Equal(of(was, id), of(now, id)) {
			changed = append(changed, a.netsh.machines[id])
		}
	}
	if len(changed) > 0 && !a.netAdmin() {
		return errSharedByAdmin
	}
	// settings.json keeps the others', those a kakel before this left
	// for a shared machine whose list didn't change too.
	if err := a.settings.EditLocations(func(kept []settings.Favourite) ([]settings.Favourite, error) {
		mine := slices.DeleteFunc(slices.Clone(now), func(f settings.Favourite) bool { _, ok := a.netsh.machines[f.Machine]; return ok })
		for _, f := range kept {
			if _, ok := a.netsh.machines[f.Machine]; ok && !slices.ContainsFunc(changed, func(sm sharedMachine) bool { return sm.ID == f.Machine }) {
				mine = append(mine, f)
			}
		}
		return mine, nil
	}); err != nil {
		return err
	}
	for _, sm := range changed {
		locs := of(now, sm.ID)
		if err := a.editSharedFiles(sm, "keep the folders saved for "+sm.Body.Name, func(b *sharedBody) { b.Locations = locs }); err != nil {
			return err
		}
	}
	return nil
}

// netMoveOut moves what a kakel before this kept in settings.json for
// the shared machines: the shell each runs into here.json, and where its
// files open, its locations and their order into its record, on an
// admin kakel. Each leaves settings.json once kept in its new place. A
// shell kept for a shared machine no longer shared goes too, as an older
// kakel refuses settings.json over it. A kakel that may not write the
// records leaves the files where they are: an older kakel reads them,
// and they still show.
func (a *app) netMoveOut() {
	if a.settings == nil || a.net.cur.Load() == nil || a.settings.Err() != nil {
		return
	}
	a.netshReady()
	shells := a.settings.ServerShells()
	var dropShells []string
	hereChanged := false
	for _, id := range slices.Sorted(maps.Keys(shells)) {
		if !remote.IsShared(id) {
			continue
		}
		if _, ok := a.netsh.machines[id]; !ok {
			// Shared no longer, as every record was read: it runs nothing.
			if a.netsh.read && a.netsh.skipped == 0 {
				dropShells = append(dropShells, id)
			}
			continue
		}
		h := a.netsh.here.Machines[id]
		if h.Shell == "" && hasSharedProfile(a.netsh.machines[id], shells[id]) {
			h.Shell = shells[id]
			a.netsh.here.Machines[id] = h
			hereChanged = true
		}
		dropShells = append(dropShells, id)
	}
	if hereChanged {
		if err := a.saveHere(); err != nil {
			log.Printf("network: couldn't move the shells of shared machines out of settings.json, so an older kakel can't read it: %v", err)
			dropShells = slices.DeleteFunc(dropShells, func(id string) bool { _, ok := a.netsh.machines[id]; return ok })
		}
	}
	for _, id := range dropShells {
		if err := a.settings.PutServerShell(id, ""); err != nil {
			log.Printf("network: take the shell of a shared machine out of settings.json: %v", err)
		}
	}

	if a.netAdmin() {
		a.netMoveFilesOut()
	}
	a.st.ServerShells = a.serverShellsNow()
	a.netFilesPublish()
	a.st.FilesDefault = a.filesDefaultNow()
	a.showFavourites()
}

// netMoveFilesOut is netMoveOut for where the shared machines' files
// open, their locations and their order.
func (a *app) netMoveFilesOut() {
	defs := a.settings.FilesDefault()
	order := a.settings.LocationOrder()
	locs := a.settings.Locations()
	for _, id := range slices.Sorted(maps.Keys(a.netsh.machines)) {
		var mine []settings.Favourite
		for _, l := range locs {
			if l.Machine == id {
				l.Machine = ""
				mine = append(mine, l)
			}
		}
		def, hasDef := defs[id]
		ord, hasOrd := order[id]
		if len(mine) == 0 && !hasDef && !hasOrd {
			continue
		}
		sm := a.netsh.machines[id]
		b := sm.Body
		changed := false
		if hasDef && b.FilesDefault == "" {
			b.FilesDefault, changed = def, true
		}
		if hasOrd && len(b.LocationOrder) == 0 {
			b.LocationOrder, changed = slices.Clone(ord), true
		}
		for _, l := range mine {
			if !slices.ContainsFunc(b.Locations, func(o settings.Favourite) bool { return o.Path == l.Path }) {
				b.Locations, changed = append(slices.Clone(b.Locations), l), true
			}
		}
		name := b.Name
		drop := func() {
			if err := a.settings.DropFilesOn(id); err != nil {
				log.Printf("network: take the folders of %s out of settings.json: %v", name, err)
			}
			a.showFavourites()
		}
		if !changed {
			drop()
			continue
		}
		// Once a run: a write that fails would otherwise go again on
		// every read the write itself sets off.
		if a.netsh.filesMoveTried[id] {
			continue
		}
		if a.netsh.filesMoveTried == nil {
			a.netsh.filesMoveTried = map[string]bool{}
		}
		a.netsh.filesMoveTried[id] = true
		sm.Body = b
		a.netsh.machines[id] = sm
		body, err := jsonv2.Marshal(sm.Body)
		if err != nil {
			log.Printf("network: move the folders of %s to its record: %v", name, err)
			continue
		}
		rec := sm.Rec
		// The user didn't ask for it, so a failure is logged, not said:
		// the folders stay in settings.json, and still show.
		a.netWriteOr("keep the folders of "+name+" for your computers", func(m *netmember.Member) error {
			return m.WriteShared(rec, network.KindMachine, body)
		}, func() {
			log.Printf("network: moved where the files of %s open and its locations from settings.json to its record, for your computers", name)
			drop()
		}, func(err error) {
			log.Printf("network: couldn't move the folders of %s from settings.json to its record, so they stay there until kakel starts again: %v", name, err)
		})
	}
}

// netShellsGone forgets each shell this kakel runs on a shared machine
// that its record, as just read, doesn't hold among its profiles, nor
// settings.json under its shared ID:
// removed here or on another kakel, while this one was closed too. A
// machine the read left out keeps its shell: its record may only have
// failed to open this time.
func (a *app) netShellsGone() {
	changed := false
	for _, id := range slices.Sorted(maps.Keys(a.netsh.here.Machines)) {
		h := a.netsh.here.Machines[id]
		if h.Shell == "" {
			continue
		}
		sm, ok := a.netsh.machines[id]
		if !ok || hasSharedProfile(sm, h.Shell) {
			continue
		}
		// A merge whose write of the profile to the record failed keeps
		// that profile in settings.json, moved to the shared ID: the
		// shell it runs stays with it.
		if a.settings != nil && slices.ContainsFunc(a.settings.Profiles(), func(p settings.Profile) bool { return p.ID == h.Shell && p.HostID == id }) {
			continue
		}
		h.Shell = ""
		a.putHere(id, h)
		changed = true
	}
	if !changed {
		return
	}
	if err := a.saveHere(); err != nil {
		log.Printf("network: forget the shell of a profile removed from a shared machine: %v", err)
	}
}

// hasSharedProfile says whether the record of sm holds the profile id.
func hasSharedProfile(sm sharedMachine, id string) bool {
	return slices.ContainsFunc(sm.Body.Profiles, func(p settings.Profile) bool { return p.ID == id })
}

// keepFilesHere puts in settings.json, for the machine id of this kakel's
// own that the shared machine sm becomes, the shell this kakel runs on
// it, where its files open, its locations and their order.
func (a *app) keepFilesHere(sm sharedMachine, id string) error {
	b := sm.Body
	if sh := a.netsh.here.Machines[sm.ID].Shell; sh != "" && !hasSharedProfile(sm, sh) {
		// A profile removed since: its new terminal runs the account's
		// shell, and settings.json would refuse the one it can't find.
		log.Printf("network: %s ran the profile %q, which it no longer has, so its new terminal runs the account's shell", b.Name, sh)
	} else if sh != "" {
		if err := a.settings.PutServerShell(id, sh); err != nil {
			return fmt.Errorf("keep the shell it runs: %w", err)
		}
	}
	if b.FilesDefault != "" {
		if err := a.settings.PutFilesDefault(id, b.FilesDefault); err != nil {
			return fmt.Errorf("keep where its files open: %w", err)
		}
	}
	if len(b.LocationOrder) > 0 {
		if err := a.settings.PutLocationOrder(id, b.LocationOrder); err != nil {
			return fmt.Errorf("keep the order of its folders: %w", err)
		}
	}
	if len(b.Locations) == 0 {
		return nil
	}
	if err := a.settings.EditLocations(func(kept []settings.Favourite) ([]settings.Favourite, error) {
		for _, l := range b.Locations {
			l.Machine = id
			if !slices.ContainsFunc(kept, func(o settings.Favourite) bool { return o.Machine == id && o.Path == l.Path }) {
				kept = append(kept, l)
			}
		}
		return kept, nil
	}); err != nil {
		return fmt.Errorf("keep its locations: %w", err)
	}
	return nil
}
