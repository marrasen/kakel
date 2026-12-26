package view

import (
	"strings"

	"github.com/marrasen/kakel/app"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"

	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/settings"
	shellfind "github.com/marrasen/kakel/shells"
	"github.com/marrasen/kakel/ui"
)

// The window's shortcuts: kakel's own chords, for the commands this
// window has so far. Each is Ctrl+Shift and a key, or Ctrl with a key
// no shell reads, so the shell keeps the rest.

// Shortcuts returns the chords the window takes, by command.
func Shortcuts() *ui.Keymap {
	keys := ui.NewKeymap()
	keys.MustBind(map[ui.Chord]string{
		{Key: input.KeyD, Mods: input.ModCtrl | input.ModShift}:        "pane.splitRight",
		{Key: input.KeyE, Mods: input.ModCtrl | input.ModShift}:        "pane.splitDown",
		{Key: input.KeyU, Mods: input.ModCtrl | input.ModShift}:        "pane.popOut",
		{Key: input.KeyM, Mods: input.ModCtrl | input.ModShift}:        "pane.maximize",
		{Key: input.KeyS, Mods: input.ModCtrl | input.ModShift}:        "secrets.use",
		{Key: input.KeyW, Mods: input.ModCtrl | input.ModShift}:        "pane.close",
		{Key: input.KeyTab, Mods: input.ModCtrl}:                       "pane.next",
		{Key: input.KeyTab, Mods: input.ModCtrl | input.ModShift}:      "pane.previous",
		{Key: input.KeyPageDown, Mods: input.ModCtrl}:                  "tab.next",
		{Key: input.KeyPageUp, Mods: input.ModCtrl}:                    "tab.previous",
		{Key: input.KeyPageDown, Mods: input.ModCtrl | input.ModShift}: "tab.moveRight",
		{Key: input.KeyPageUp, Mods: input.ModCtrl | input.ModShift}:   "tab.moveLeft",
		{Key: input.KeyT, Mods: input.ModCtrl | input.ModShift}:        "conn.terminal",
		{Key: input.KeyB, Mods: input.ModCtrl | input.ModShift}:        "sidebar.toggle",
		{Key: input.KeyV, Mods: input.ModCtrl | input.ModShift}:        "edit.paste",
		{Key: input.KeyV, Mods: input.ModCtrl | input.ModAlt}:          "edit.pasteImage",
		{Key: input.KeyC, Mods: input.ModCtrl | input.ModShift}:        "edit.copy",
		{Key: input.KeyX, Mods: input.ModCtrl | input.ModShift}:        "edit.cut",
		{Key: input.KeyInsert, Mods: input.ModCtrl}:                    "edit.copy",
		{Key: input.KeyInsert, Mods: input.ModShift}:                   "edit.paste",
		{Key: input.KeyPageUp, Mods: input.ModShift}:                   "view.scrollUp",
		{Key: input.KeyPageDown, Mods: input.ModShift}:                 "view.scrollDown",
		{Key: input.KeyK, Mods: input.ModCtrl | input.ModShift}:        "palette.open",
		{Key: input.KeyF10}: "menu.open",
		{Key: input.KeyF11}: "view.fullScreen",
		{Key: input.KeyL, Mods: input.ModCtrl | input.ModShift}:      "sidebar.focus",
		{Key: input.KeyH, Mods: input.ModCtrl | input.ModShift}:      "help.shortcuts",
		{Key: input.KeyPlus, Mods: input.ModCtrl}:                    "font.increase",
		{Key: input.KeyN, Mods: input.ModCtrl | input.ModShift}:      "server.connect",
		{Key: input.KeyEquals, Mods: input.ModCtrl}:                  "font.increase",
		{Key: input.KeyEquals, Mods: input.ModCtrl | input.ModShift}: "font.increase",
		{Key: input.KeyMinus, Mods: input.ModCtrl}:                   "font.decrease",
		{Key: input.Key0, Mods: input.ModCtrl}:                       "font.reset",
		{Key: input.KeyA, Mods: input.ModCtrl | input.ModShift}:      "view.switcher",
		{Key: input.KeyComma, Mods: input.ModCtrl}:                   "app.settings",
	})
	return keys
}

// commands are what the palette offers, in gridterm's words.
var commands = []struct{ id, title string }{
	{"conn.terminal", "New Terminal"},
	{"conn.files", "New File Manager"},
	{"pane.splitRight", "Split Right"},
	{"pane.splitDown", "Split Down"},
	{"pane.popOut", "Pane into Tabs Beside"},
	{"pane.close", "Close Pane"},
	{"pane.next", "Next Recent Pane"},
	{"pane.previous", "Previous Recent Pane"},
	{"pane.nextInSidebar", "Next Pane"},
	{"pane.previousInSidebar", "Previous Pane"},
	{"tab.new", "New Tab"},
	{"tab.next", "Next Tab"},
	{"tab.previous", "Previous Tab"},
	{"tab.moveRight", "Move Tab Right"},
	{"tab.moveLeft", "Move Tab Left"},
	{"tab.close", "Close Tab"},
	{"tab.newWindow", "Move Tab to New Window"},
	{"files.manager", "Files in a New Window"},
	{"servers.window", "Open Machines Window"},
	{"secrets.window", "Open Secrets Window"},
	{"view.switcher", "All Panes"},
	{"pane.rename", "Rename Pane"},
	{"sidebar.toggle", "Machines"},
	{"view.theme", "Choose Theme"},
	{"view.editTheme", "Edit Theme"},
	{"font.increase", "Larger Font"},
	{"font.decrease", "Smaller Font"},
	{"font.reset", "Reset Font Size"},
	{"server.connect", "Quick Connect"},
	{"server.add", "Add Server"},
	{"server.import", "Import from SSH Config"},
	{"secrets.open", "Show Secrets"},
	{"secrets.pane", "Manage Secrets"},
	{"secrets.use", "Use Secret"},
	{"secrets.change", "Edit Secret"},
	{"secrets.forget", "Remove Secret"},
	{"secrets.addKey", "Add Secrets Key"},
	{"secrets.addPassphrase", "Add Secrets Passphrase"},
	{"secrets.removeKey", "Remove Secrets Key"},
	{"secrets.add", "Add Secret"},
	{"secrets.addNote", "Add Note"},
	{"secrets.lock", "Lock Secrets"},
	{"secrets.autoLock", "Auto-Lock Secrets"},
	{"secrets.export", "Export Secrets"},
	{"secrets.import", "Import Secrets"},
	{"agent.share", settings.AgentName},
	{"agent.take", "Stop Sharing Pane"},
	{"agent.permissions", "Agent Permissions"},
	{"agent.typed", "Typing History"},
	{"share.pane", "Sharing"},
	{"app.network", "Network"},
	{"share.link", "Share This Window…"},
	{"share.stop", "Stop Sharing Window"},
	{"serve.window", settings.EverythingName},
	{"serve.attach", "Connect to Another kakel"},
	{"serve.ssh", "Tunnels with ssh"},
	{"conn.disconnect", "Disconnect"},
	{"pane.maximize", "Maximize Pane"},
	{"view.fullScreen", "Full Screen"},
	{"view.pin", "Always on Top"},
	{"pane.typeAll", "Type in All Panes"},
	{"conn.command", "Run Command"},
	{"pane.scrollback", "Find in Scrollback"},
	{"sidebar.focus", "Go to Machines"},
	{"sidebar.closeRow", "Close Selected Row"},
	{"conn.clearFinished", "Clear Finished"},
	{"server.editThis", "Edit This Server"},
	{"server.forget", "Remove This Server"},
	{"server.reload", "Reload Server List"},
	{"shell.termProgram", "Terminal Identity"},
	{"help.shortcuts", "Edit Shortcuts"},
	{"shortcuts.write", "New Shortcuts File"},
	{"shortcuts.reload", "Reload Shortcuts"},
	{"view.themesStart", "New Theme File"},
	{"view.themesReload", "Reload Themes"},
	{"help.files", "File Locations"},
	{"app.about", "About kakel"},
	{"app.tray", "Tray Icon"},
	{"app.launcher", "Open Launcher"},
	{"app.launcherKey", "Launcher Key"},
	{"app.thisComputer", "This Computer"},
	{"app.install", "Install kakel"},
	{"app.settings", "Settings"},
	{"app.autostart", "Start with Computer"},
	{"app.folders", "Default File Manager"},
	{"sshkey.make", "New SSH Key"},
	{"sshkey.lock", "Lock SSH Keys"},
	{"sshkey.forget", "Remove Saved Key"},
	{"sshkey.add", "Add Saved Key"},
	{"files.copies", "Saved Copies"},
	{"window.rename", "Rename Window"},
	{"layout.save", "Save Layout"},
	{"layout.manage", "Manage Layouts"},
	{"view.jobs", "Show Jobs"},
	{"view.log", "Window Log"},
	{"conn.tunnel", "Open Tunnel"},
	{"conn.socks", "Open SOCKS Proxy"},
	{"edit.cut", "Cut"},
	{"edit.copy", "Copy"},
	{"edit.selectAll", "Select All"},
	{"edit.paste", "Paste"},
	{"edit.pasteImage", "Paste Image as File"},
	{"view.scrollUp", "Scroll Page Up"},
	{"view.scrollDown", "Scroll Page Down"},
	{"menu.open", "Open the Menus"},
	{"app.exit", "Exit"},
}

// itemPrefixes start the ids of commands on one thing of many: a saved
// server, a machine, a folder, a shell, a saved command or tunnel. They
// are gridterm's, so a shortcuts file written for gridterm works here.
var itemPrefixes = []string{
	"server.open.", "server.edit.", "server.remove.", "conn.log.",
	"conn.terminal.", "conn.login.", "conn.files.", "conn.saved.", "conn.savedtunnel.",
	shellfind.CommandPrefix, "shell.pick.", "font.use.", layoutOpenPrefix,
}

// isItem reports whether id names a command on one thing of many.
func isItem(id string) bool {
	for _, p := range itemPrefixes {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// aliases are gridterm's other names for commands, so a shortcuts file
// written for gridterm runs here as it did there.
var aliases = map[string]string{
	// gridterm's New Terminal beside the focused pane, which here opens
	// on the stage as New Terminal does.
	"pane.open": "conn.terminal",
}

// commandIcons are the icons the menus and the palette show beside a
// command.
var commandIcons = map[string]*icon.Icon{
	"conn.terminal":          icon.SquareTerminal,
	"pane.splitRight":        icon.Columns2,
	"pane.splitDown":         icon.Rows2,
	"pane.popOut":            icon.SquareArrowOutUpRight,
	"pane.close":             icon.X,
	"pane.next":              icon.Redo2,
	"pane.previous":          icon.Undo2,
	"pane.maximize":          icon.Maximize2,
	"pane.nextInSidebar":     icon.ArrowDown,
	"tab.next":               icon.ArrowRight,
	"tab.previous":           icon.ArrowLeft,
	"tab.close":              icon.X,
	"tab.moveLeft":           icon.ChevronsLeft,
	"tab.newWindow":          icon.AppWindow,
	"servers.window":         icon.Server,
	"secrets.window":         icon.Lock,
	"tab.moveRight":          icon.ChevronsRight,
	"pane.previousInSidebar": icon.ArrowUp,
	"view.switcher":          icon.LayoutGrid,
	"pane.rename":            icon.Pencil,
	"window.rename":          icon.Pencil,
	"sidebar.toggle":         icon.PanelLeft,
	"sidebar.focus":          icon.PanelLeftOpen,
	"view.theme":             icon.Palette,
	"view.editTheme":         icon.Paintbrush,
	"app.exit":               icon.LogOut,
	"menu.open":              icon.Menu,
	"edit.copy":              icon.Copy,
	"edit.cut":               icon.Scissors,
	"tab.new":                icon.Plus,
	"edit.selectAll":         icon.TextSelect,
	"edit.paste":             icon.ClipboardPaste,
	"edit.pasteImage":        icon.ImagePlus,
	"pane.scrollback":        icon.TextSearch,
	"view.fullScreen":        icon.Maximize,
	"view.pin":               icon.Pin,
	"pane.typeAll":           icon.Keyboard,
	"view.jobs":              icon.ListChecks,
	"font.increase":          icon.AArrowUp,
	"font.decrease":          icon.AArrowDown,
	"font.reset":             icon.ALargeSmall,
	"view.scrollUp":          icon.ChevronsUp,
	"view.scrollDown":        icon.ChevronsDown,
	"conn.clearFinished":     icon.ListX,
	"conn.command":           icon.SquareChevronRight,
	"conn.files":             icon.Folder,
	"conn.tunnel":            icon.Cable,
	"conn.socks":             icon.Network,
	"files.copies":           icon.Bookmark,
	"layout.save":            icon.Save,
	"layout.manage":          icon.LayoutPanelLeft,
	"conn.disconnect":        icon.Unplug,
	"server.editThis":        icon.Pencil,
	"server.forget":          icon.Trash2,
	"agent.share":            icon.Bot,
	"agent.permissions":      icon.ShieldCheck,
	"agent.typed":            icon.History,
	"share.pane":             icon.Share2,
	"share.link":             icon.Link,
	"share.stop":             icon.Unlink,
	"serve.window":           icon.ScreenShare,
	"serve.ssh":              icon.ScreenShare,
	"serve.attach":           icon.Plug,
	"secrets.open":           icon.Vault,
	"secrets.add":            icon.Plus,
	"secrets.addNote":        icon.StickyNote,
	"secrets.export":         icon.Upload,
	"secrets.import":         icon.Download,
	"secrets.lock":           icon.Lock,
	"secrets.autoLock":       icon.Timer,
	"sshkey.make":            icon.KeyRound,
	"sshkey.forget":          icon.KeySquare,
	"sshkey.add":             icon.KeyRound,
	"files.manager":          icon.FolderOpen,
	"sshkey.lock":            icon.LockKeyhole,
	"shell.termProgram":      icon.IdCard,
	"view.themesStart":       icon.FilePlus,
	"shortcuts.write":        icon.FilePlus,
	"view.themesReload":      icon.RefreshCw,
	"shortcuts.reload":       icon.RefreshCw,
	"server.reload":          icon.RefreshCw,
	"help.files":             icon.FolderCog,
	"palette.open":           icon.Command,
	"help.shortcuts":         icon.Keyboard,
	"view.log":               icon.ScrollText,
	"app.about":              icon.Info,
	"app.tray":               icon.PanelBottom,
	"app.launcher":           icon.Search,
	"app.launcherKey":        icon.Keyboard,
	"app.thisComputer":       icon.Monitor,
	"app.install":            icon.Download,
	"app.settings":           icon.Settings,
	"app.network":            icon.Network,
	"app.autostart":          icon.Power,
	"app.folders":            icon.FolderOpen,
	"server.connect":         icon.Plug,
	"server.add":             icon.Plus,
	"server.import":          icon.FileInput,
	"secrets.pane":           icon.Vault,
	"secrets.use":            icon.KeyRound,
	"secrets.change":         icon.Pencil,
	"secrets.forget":         icon.Trash2,
	"secrets.addKey":         icon.KeyRound,
	"secrets.addPassphrase":  icon.RectangleEllipsis,
	"secrets.removeKey":      icon.Trash2,
	"agent.take":             icon.BotOff,
	"sidebar.closeRow":       icon.X,
}

// menus are the menubar's menus, in gridterm's order and words, with
// the commands this window has so far. A line goes above an item that
// starts a group.
var menus = []struct {
	title string
	items []menuItem
}{
	{"File", []menuItem{
		{id: "conn.terminal", title: "New Terminal"},
		{id: "conn.files", title: "New File Manager"},
		{id: "files.manager", title: "Files in a New Window"},
		{title: "Layouts", sub: "layouts", group: true},
		{id: "app.settings", title: "Settings", group: true, keyFirst: true},
		{title: "Close", caption: true}, {id: "pane.close", title: "Pane"},
		{id: "app.exit", title: "Exit", group: true, keyFirst: true},
	}},
	{"Edit", []menuItem{
		{id: "edit.cut", title: "Cut"}, {id: "edit.copy", title: "Copy"}, {id: "edit.paste", title: "Paste"},
		{id: "edit.selectAll", title: "Select All"},
		{id: "edit.pasteImage", title: "Paste Image as File"},
		{id: "pane.scrollback", title: "Find in Scrollback…", group: true},
	}},
	{"View", []menuItem{
		{id: "sidebar.toggle", title: "Machines"},
		{id: "servers.window", title: "Open Machines Window"},
		{id: "pane.maximize", title: "Maximize Pane"},
		{id: "view.fullScreen", title: "Full Screen"},
		{id: "view.pin", title: "Always on Top"},
		{id: "view.jobs", title: "Jobs"},
		{title: "Font", caption: true},
		{id: "font.increase", title: "Larger"}, {id: "font.decrease", title: "Smaller"}, {id: "font.reset", title: "Reset"},
		{title: "Scrollback", caption: true},
		{id: "view.scrollUp", title: "Page Up"}, {id: "view.scrollDown", title: "Page Down"},
	}},
	{"Pane", []menuItem{
		{title: "Split", caption: true},
		{id: "pane.splitRight", title: "Right"}, {id: "pane.splitDown", title: "Down"}, {id: "pane.popOut", title: "Into Tabs Beside"},
		{title: "Go To", caption: true},
		{id: "pane.nextInSidebar", title: "Next"}, {id: "pane.previousInSidebar", title: "Previous"},
		{id: "view.switcher", title: "All Panes…"}, {id: "sidebar.focus", title: "Machines"},
		{id: "pane.typeAll", title: "Type in All Panes", group: true},
		{id: "pane.rename", title: "Rename…", keyFirst: true},
		{id: "window.rename", title: "Rename Window…"},
		{id: "conn.clearFinished", title: "Clear Finished"},
	}},
	{"Tab", []menuItem{
		{id: "tab.new", title: "New Tab"},
		{title: "Go To", caption: true},
		{id: "tab.next", title: "Next"}, {id: "tab.previous", title: "Previous"},
		{title: "Move", caption: true},
		{id: "tab.moveLeft", title: "Left"}, {id: "tab.moveRight", title: "Right"},
		{id: "tab.newWindow", title: "Tab to New Window"},
		{id: "tab.close", title: "Close Tab", group: true},
	}},
	{"Machine", []menuItem{
		{title: "Open Here", caption: true},
		{id: "conn.terminal", title: "Terminal"}, {id: "conn.command", title: "Command…"},
		{id: "conn.files", title: "Files"},
		{id: "conn.tunnel", title: "Tunnel…"}, {id: "conn.socks", title: "SOCKS Proxy…"},
		{id: "files.copies", title: "Saved Copies…", group: true},
		{id: "conn.disconnect", title: "Disconnect", group: true},
		{id: "server.editThis", title: "Machine Settings…"}, {id: "server.forget", title: "Remove This Server…"},
	}},
	// The Machines menu is made from the saved servers.
	{"Machines", nil},
	{"Share", []menuItem{
		{id: "share.pane", title: "Sharing"},
		{title: "With a Web Browser", caption: true},
		{id: "share.link", title: "Share This Window…"}, {id: "share.stop", title: "Stop Sharing Window"},
		{title: "With an Agent", caption: true},
		{id: "agent.share", title: settings.AgentName}, {id: "agent.permissions", title: "Permissions"},
		{id: "agent.typed", title: "Typing History"},
		{title: "With Another kakel", caption: true},
		{id: "serve.window", title: settings.EverythingName}, {id: "serve.attach", title: "Connect to Another kakel…"}, {id: "serve.ssh", title: "Tunnels with ssh"},
		{title: "Your Own kakels", caption: true},
		{id: "app.network", title: "Network"},
	}},
	{"Secrets", []menuItem{
		{id: "secrets.use", title: "Use Secret…"},
		{id: "secrets.open", title: "Show Secrets"},
		{id: "secrets.window", title: "Open Secrets Window"},
		{id: "secrets.add", title: "Add Secret…"}, {id: "secrets.addNote", title: "Add Note…"},
		{id: "secrets.export", title: "Export…", group: true}, {id: "secrets.import", title: "Import…"},
		{id: "secrets.lock", title: "Lock", group: true}, {id: "secrets.autoLock", title: "Auto-Lock…"},
		{title: "SSH Keys", caption: true},
		{id: "sshkey.make", title: "New SSH Key…"}, {id: "sshkey.lock", title: "Lock SSH Keys"},
		{id: "sshkey.add", title: "Add Saved Key…"}, {id: "sshkey.forget", title: "Remove Saved Key…"},
	}},
	{"Help", []menuItem{
		{id: "palette.open", title: "All Commands…"},
		{id: "help.shortcuts", title: "Edit Shortcuts"},
		{id: "view.log", title: "Window Log", group: true},
		{id: "app.about", title: "About kakel", group: true},
	}},
}

// commandAlso are other words a command is found by in the palette, as
// people ask for it: "quit" for Exit, "zoom in" for a larger font.
var commandAlso = map[string][]string{
	"font.increase":         {"zoom in", "bigger", "larger"},
	"font.decrease":         {"zoom out", "smaller"},
	"font.reset":            {"zoom", "default", "actual size"},
	"edit.pasteImage":       {"picture", "screenshot", "path"},
	"secrets.pane":          {"secrets", "password", "vault", "note", "overview"},
	"secrets.use":           {"secret", "password", "type", "copy", "paste", "vault", "credential"},
	"secrets.open":          {"secrets", "password", "vault", "note", "credential"},
	"secrets.add":           {"password", "vault", "keep", "new"},
	"secrets.addNote":       {"secret", "vault", "recovery", "licence", "license", "keep"},
	"secrets.change":        {"password", "vault", "note", "change", "rename"},
	"secrets.addKey":        {"let another key open the secrets", "vault", "password"},
	"secrets.addPassphrase": {"a way back in when every key is gone", "vault"},
	"secrets.removeKey":     {"stop a key opening the secrets", "vault", "password"},
	"secrets.export":        {"take the secrets somewhere else", "csv", "vault"},
	"secrets.import":        {"bring secrets in from another manager", "csv"},
	"secrets.autoLock":      {"lock after", "timeout", "idle", "unused", "vault"},
	"secrets.forget":        {"forget", "password", "vault", "note", "delete"},
	"pane.scrollback":       {"search", "history", "buffer", "save", "view", "open"},
	"view.scrollUp":         {"back", "scrollback"},
	"view.scrollDown":       {"forward", "scrollback"},
	"pane.splitRight":       {"vertical"},
	"pane.splitDown":        {"horizontal"},
	"pane.popOut":           {"unsplit", "detach", "take out of its split", "new tab", "tab"},
	"tab.next":              {"switch", "right"},
	"tab.new":               {"open", "add", "plus"},
	"edit.cut":              {"move", "files"},
	"tab.previous":          {"switch", "left"},
	"tab.moveRight":         {"reorder", "shift"},
	"tab.moveLeft":          {"reorder", "shift"},
	"tab.close":             {"pane"},
	"tab.newWindow":         {"detach", "tear off", "pop out", "own window"},
	"servers.window":        {"tool window", "machines", "sidebar", "own window"},
	"secrets.window":        {"tool window", "password", "vault", "own window"},
	"conn.terminal":         {"new terminal", "terminal", "pane", "shell", "like this one", "same shell", "same server", "duplicate", "clone", "new tab"},
	"view.fullScreen":       {"fill", "maximise", "maximize", "hide the menus"},
	"view.pin":              {"pin", "keep on top", "float", "stay on top"},
	"pane.typeAll":          {"broadcast", "synchronize", "sync panes", "every pane", "same input"},
	"app.exit":              {"quit", "close this window"},
	"app.about":             {"version"},
	"app.tray":              {"system tray", "notification area", "keep running", "background", "close to tray"},
	"app.launcher":          {"find a machine", "search", "quick", "connect", "global", "hot key"},
	"app.launcherKey":       {"global shortcut", "hot key", "shift+win+k", "change"},
	"app.thisComputer":      {"local", "start folder", "starting directory", "working directory", "default shell", "settings"},
	"app.install":           {"setup", "start menu", "shortcut", "programs"},
	"app.settings":          {"preferences", "options", "update", "upgrade", "new version", "beta", "sound", "audio", "bell", "rings", "animation", "title bar", "window manager", "decorations"},
	"app.autostart":         {"start with windows", "login", "startup", "boot", "tray"},
	"app.folders":           {"file explorer", "default file manager", "win+e", "browse"},
	"server.connect":        {"ssh", "host", "machine"},
	"server.add":            {"new", "save"},
	"server.import":         {"ssh config", "~/.ssh/config", "openssh", "hosts"},
	"server.reload":         {"reread"},
	"files.copies":          {"saved", "file", "again", "repeat"},
	"window.rename":         {"call", "name this window", "title"},
	"layout.save":           {"window", "workspace", "session", "arrangement", "splits", "tabs", "save", "keep"},
	"layout.manage":         {"layouts", "window", "workspace", "session", "open at start", "rename", "remove"},
	"share.pane":            {"share", "people", "who is in", "links", "relay", "stop all sharing", "disconnect"},
	"share.link":            {"guest", "browser", "web", "url", "invite", "send a link", "pair", "collaborate", "screen share", "let somebody in", "read only", "watch"},
	"share.stop":            {"link", "guest", "unshare", "end", "disconnect", "kick out", "let nobody in"},
	"serve.window":          {"share", "listen", "serve", "serve this window", "serving", "stop serving", "window", "turn on", "turn off", "remote access", "everything"},
	"serve.attach":          {"window", "connect to window", "another window", "attach", "take over", "remote access", "share panes", "serve", "served"},
	"serve.ssh":             {"serve", "ssh", "tunnel", "port forward", "-L", "-J", "jump", "proxycommand", "relay pipe", "openssh"},
	"agent.take":            {"take this pane out of the share", "remove", "unshare"},
	"agent.share":           {"share panes", "share with an agent", "agent share", "share pane with agent", "hand over", "add this pane to the share", "ai agent", "show the share", "code", "prompt", "setup"},
	"agent.typed":           {"what the agent typed", "input", "sent"},
	"view.theme":            {"colour", "color", "colors", "scheme"},
	"view.editTheme":        {"theme editor", "cursor", "glide", "animation", "motion", "colour", "color", "corners"},
	"view.themesReload":     {"colour", "color", "colors", "reread"},
	"view.themesStart":      {"colour", "color", "colors", "write", "create", "edit"},
	"pane.maximize":         {"fill", "zoom", "restore", "full"},
	"shell.termProgram":     {"term_program", "compatibility", "pictures", "images", "calls itself"},
	"sshkey.make":           {"make", "create", "generate", "keygen", "ed25519"},
	"sshkey.forget":         {"forget", "kept", "delete", "list", "identity", "clear"},
	"sshkey.add":            {"existing key", "import", "id_rsa", "id_ed25519", "identity", "private key"},
	"files.manager":         {"new file manager window", "files", "explorer", "finder", "folders", "browse"},
	"sidebar.toggle":        {"show", "hide", "toggle", "connections", "panel", "sidebar", "machines", "window"},
	"sidebar.focus":         {"go to the connections", "panel", "focus sidebar", "machines"},
	"conn.command":          {"here", "program", "execute"},
	"conn.tunnel":           {"forward", "port", "local", "remote"},
	"conn.socks":            {"tunnel", "dynamic"},
	"conn.files":            {"new file manager", "file manager", "files here", "file browser", "browse", "explorer", "sftp", "folder", "directory"},
	"conn.disconnect":       {"close the connection", "machine", "server", "log out"},
	"help.shortcuts":        {"keys", "keyboard", "help"},
	"app.network":           {"your computers", "join", "invite", "add a kakel", "recovery code", "roster", "tailscale"},
	"help.files":            {"where kakel keeps its files", "settings", "config"},
	"view.log":              {"show what the window has logged", "debug", "errors"},
	"shortcuts.write":       {"write", "starting", "keyboard", "create"},
	"shortcuts.reload":      {"keyboard", "reread"},
	"view.switcher":         {"overview", "every pane", "grid"},
}

// menuItem is one line of a menu: a command, or a caption over the
// group under it. A line goes above an item that starts a group, and
// above every caption but a menu's first line.
type menuItem struct {
	id, title string
	group     bool
	caption   bool
	// pane is the command of the pane in front a line runs, for a line
	// of its menus, with hint its keys and on its tick.
	pane, hint string
	on         bool
	// keyFirst picks the line's access key before the other lines of
	// its menu do, for a line whose letters the lines above it would
	// all take.
	keyFirst bool
	// sub names the submenu the line opens, in place of a command: its
	// lines are made from the window's state, by submenus.
	sub string
	// ic is the line's icon, for a line whose command has none of its
	// own, and info makes it a line that says and does nothing.
	ic   *icon.Icon
	info bool
	// off dims a line that cannot run now.
	off bool
}

// chordLabel writes a chord the way a desktop menu does, as
// Ctrl+Shift+K.
func chordLabel(c ui.Chord) string {
	parts := strings.Split(c.String(), "+")
	for i, s := range parts {
		if s != "" {
			parts[i] = strings.ToUpper(s[:1]) + s[1:]
		}
	}
	return strings.Join(parts, "+")
}

// commandIntent returns what the window asks the program for, for a
// command the program carries out.
func commandIntent(id string) (gunim.Intent, bool) {
	switch id {
	case "pane.splitRight":
		return app.SplitPane{}, true
	case "pane.splitDown":
		return app.SplitPane{Vertical: true}, true
	case "pane.popOut":
		return app.PopOut{}, true
	case "pane.close":
		return app.ClosePane{}, true
	case "edit.pasteImage":
		return app.PasteImageAsFile{}, true
	case "tab.new":
		return app.NewTab{}, true
	case "tab.next":
		return app.NextTab{}, true
	case "tab.previous":
		return app.NextTab{Back: true}, true
	case "tab.moveRight":
		return app.ShiftTab{}, true
	case "tab.moveLeft":
		return app.ShiftTab{Back: true}, true
	case "tab.close":
		return app.ClosePane{}, true
	case "app.tray":
		return app.ToggleTray{}, true
	case "app.launcher":
		return app.OpenLauncher{}, true
	case "app.autostart":
		return app.ToggleAutostart{}, true
	case "app.folders":
		return app.ToggleFolders{}, true
	case "pane.nextInSidebar":
		return app.NextPane{}, true
	case "pane.previousInSidebar":
		return app.NextPane{Back: true}, true
	case "conn.terminal":
		return app.NewTerminal{}, true
	case "secrets.pane":
		return app.ShowSecrets{}, true
	case "secrets.addKey":
		return app.AddSecretsKey{}, true
	case "sidebar.toggle":
		return app.ToggleServers{}, true
	case "app.exit":
		return app.Exit{}, true
	case "conn.files":
		return app.OpenFiles{}, true
	case "view.editTheme":
		return app.ShowThemeEditor{}, true
	case "view.jobs":
		return app.ShowJobs{}, true
	case "files.copies":
		return app.ShowCopies{}, true
	case "layout.manage":
		return app.ShowLayouts{}, true
	case "server.reload":
		return app.ReloadServers{}, true
	case "sshkey.lock":
		return app.LockKeys{}, true
	case "shortcuts.reload":
		return app.ReloadShortcuts{}, true
	case "view.themesReload":
		return app.ReloadThemes{}, true
	case "view.themesStart":
		return app.WriteThemeFile{}, true
	case "conn.clearFinished":
		return app.ClearFinished{}, true
	case "secrets.open":
		return app.ShowSecrets{}, true
	case "secrets.lock":
		return app.LockSecrets{}, true
	case "view.log":
		return app.ShowLog{}, true
	case "font.increase":
		return app.FontSize{Step: 1}, true
	case "font.decrease":
		return app.FontSize{Step: -1}, true
	case "font.reset":
		return app.FontSize{}, true
	}
	return nil, false
}
