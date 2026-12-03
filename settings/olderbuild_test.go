package settings

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/marrasen/kakel/internal/jsoncheck"
)

// The settings as kakel v0.12.2-beta.27 (main before shares, 81aaf285)
// read them, to check that a file this build writes still loads there:
// the user switches between builds, and a build that cannot read the
// file starts with none of its settings and saves nothing.
//
// Only the types shares changed are copied; the rest are this build's,
// unchanged since. Drop this with the old fields' mirror (see
// mirrorSharing).

type olderStored struct {
	Version int `json:"version"`
	rest    []jsoncheck.Member

	ServePort  *int            `json:"servePort,omitempty"`
	ServeOn    *bool           `json:"serveOn,omitempty"`
	ServeReach *string         `json:"serveReach,omitempty"`
	Relay      *olderRelay     `json:"relay,omitempty"`
	ShareLink  *olderShareLink `json:"shareLink,omitempty"`
	RelayLast  string          `json:"relayLast,omitempty"`

	TunnelsConnect   bool                `json:"tunnelsConnect,omitempty"`
	Proxy            string              `json:"proxy,omitempty"`
	AgentHost        *string             `json:"agentHost,omitempty"`
	Shell            *string             `json:"shell,omitempty"`
	Profiles         []Profile           `json:"profiles,omitempty"`
	ServerShells     map[string]string   `json:"serverShells,omitempty"`
	NoDisconnectAsk  []string            `json:"noDisconnectAsk,omitempty"`
	ProfileOrder     map[string][]string `json:"profileOrder,omitempty"`
	FilesDefault     map[string]string   `json:"filesDefault,omitempty"`
	Locations        []Favourite         `json:"locations,omitempty"`
	LocationOrder    map[string][]string `json:"locationOrder,omitempty"`
	Found            []FoundProfile      `json:"found,omitempty"`
	AgentMay         *AgentMay           `json:"agentMay,omitempty"`
	Commands         []SavedCommand      `json:"commands,omitempty"`
	NoTray           *bool               `json:"noTray,omitempty"`
	Updates          string              `json:"updates,omitempty"`
	Beta             *bool               `json:"beta,omitempty"`
	LauncherKey      string              `json:"launcherKey,omitempty"`
	GuestName        string              `json:"guestName,omitempty"`
	LauncherFiles    string              `json:"launcherFiles,omitempty"`
	StartFolder      string              `json:"startFolder,omitempty"`
	LocalFolders     []string            `json:"localFolders,omitempty"`
	SecretHints      []string            `json:"secretHints,omitempty"`
	SecretHintsKnown bool                `json:"secretHintsKnown,omitempty"`
	FilesInWindow    bool                `json:"filesInWindow,omitempty"`
	Favourites       []Favourite         `json:"favourites,omitempty"`
	FavouritesMoved  bool                `json:"favouritesMoved,omitempty"`
	FavouritesSeeded bool                `json:"favouritesSeeded,omitempty"`
	TrayHinted       bool                `json:"trayHinted,omitempty"`
	OldSkillOffered  bool                `json:"oldSkillOffered,omitempty"`
	ServeAtStart     string              `json:"serveAtStart,omitempty"`
	Sounds           *Alerts             `json:"sounds,omitempty"`
	Rings            *Alerts             `json:"rings,omitempty"`
	SystemTitleBar   bool                `json:"systemTitleBar,omitempty"`
	ShellSetup       *bool               `json:"shellSetup,omitempty"`
	PasteCheck       *bool               `json:"pasteCheck,omitempty"`
	TermProgram      *string             `json:"termProgram,omitempty"`
	WordStops        *string             `json:"wordStops,omitempty"`
	Tunnels          []SavedTunnel       `json:"tunnels,omitempty"`
	Copies           []SavedCopy         `json:"copies,omitempty"`
	Layouts          layoutList          `json:"layouts,omitempty"`
	LayoutPanes      layoutPaneList      `json:"layoutPanes,omitempty"`
	Keys             []string            `json:"keys,omitempty"`
	Theme            *string             `json:"theme,omitempty"`
	FontSize         *float64            `json:"fontSize,omitempty"`
	FontFamily       *string             `json:"fontFamily,omitempty"`
	Window           *WindowPlace        `json:"window,omitempty"`
	FilesWindow      *WindowPlace        `json:"filesWindow,omitempty"`
	WindowScale      *placeScale         `json:"windowScale,omitempty"`
	FilesWindowScale *placeScale         `json:"filesWindowScale,omitempty"`
}

type olderRelay struct {
	URL    string `json:"url,omitempty"`
	On     bool   `json:"on,omitempty"`
	NoPort bool   `json:"noPort,omitempty"`
	Via    string `json:"via,omitempty"`
}

type olderShareLink struct {
	Name        string `json:"name,omitempty"`
	Watch       bool   `json:"watch,omitempty"`
	ForGuest    bool   `json:"forGuest,omitempty"`
	AwayMinutes int    `json:"awayMinutes,omitempty"`
	Lasting     bool   `json:"lasting,omitempty"`
	Relay       string `json:"relay,omitempty"`
	Via         string `json:"via,omitempty"`
}

// olderRead reads raw as the older build's read did: settings it does
// not know kept aside, and anything unknown inside one it knows an
// error.
func olderRead(raw []byte) (olderStored, error) {
	var file olderStored
	known, rest, err := jsoncheck.SplitUnknown(raw, &file)
	if err != nil {
		return file, err
	}
	dec := json.NewDecoder(bytes.NewReader(known))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return file, fmt.Errorf("the older build cannot read the file: %w", err)
	}
	file.rest = rest
	return file, nil
}

// olderWrite writes file as the older build's save did: what it knows,
// then what it kept aside.
func olderWrite(file olderStored) ([]byte, error) {
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return jsoncheck.AppendUnknown(raw, file.rest)
}
