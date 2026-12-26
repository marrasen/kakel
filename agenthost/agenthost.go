// Package agenthost knows the agent programs kakel hands panes to:
// how to add kakel's MCP server to each, and the prompt that hands a
// share over.
package agenthost

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/marrasen/kakel/mcp"
	"github.com/marrasen/kakel/settings"
)

// The agent programs the prompt and setup are written for, by name.
// ClaudeCode is the one written for when none has been picked.
const (
	ClaudeCode = "Claude Code"
	codex      = "Codex"
	cursor     = "Cursor"
	other      = "Another host"
)

// Host is an agent program: Name is what the list calls it, and Called
// what a sentence does. Cmd adds an MCP server from the command line,
// and ConfigAt is where one without a command keeps its servers.
type Host struct {
	Name, Called, Cmd, ConfigAt string
}

// All are the agent programs kakel knows how to set up.
var All = []Host{
	{Name: ClaudeCode, Called: ClaudeCode, Cmd: "claude"},
	{Name: codex, Called: codex, Cmd: "codex"},
	{Name: cursor, Called: cursor, ConfigAt: "~/.cursor/mcp.json"},
	{Name: other, Called: "the host"},
}

// Named is the agent program called name, or the first for a name it
// does not know.
func Named(name string) Host {
	for _, h := range All {
		if h.Name == name {
			return h
		}
	}
	return All[0]
}

// Names are the agent programs' names, in order.
func Names() []string {
	var out []string
	for _, h := range All {
		out = append(out, h.Name)
	}
	return out
}

// ExePath is this program's path, for the MCP server's command line,
// or its bare name when the system will not say.
func ExePath() string {
	if exe, ok := Exe(); ok {
		return exe
	}
	return "kakel"
}

// Exe is where this program is, and false when the system will not say:
// then only a bare name is left, which works only on the PATH.
func Exe() (string, bool) {
	exe, err := os.Executable()
	return exe, err == nil && exe != ""
}

// Place is where an agent runs: on this computer, or on another of the
// user's kakels.
type Place struct {
	// Name is what that kakel is called, "" for this computer.
	Name string
	// Exe is the kakel program there, and OS the system, as Go names it.
	Exe, OS string
}

// Here is this computer, with kakel at exe.
func Here(exe string) Place { return Place{Exe: exe, OS: runtime.GOOS} }

// longestExe is the longest path another kakel may say it runs from.
const longestExe = 1024

// On is the kakel called name, which says it runs from exe on system.
// The path goes into a command line the user runs and a prompt an agent
// reads, so one that is not an absolute path in plain characters, or
// that the system's shell would read more into, is left out for the bare
// name, which works with kakel on the PATH.
func On(name, exe, system string) Place {
	if !slices.Contains([]string{"linux", "darwin", "windows", "freebsd", "openbsd", "netbsd"}, system) {
		return Place{Name: name, Exe: "kakel"}
	}
	// fish reads a backslash before a quote within quotes as the quote.
	whole := strings.HasPrefix(exe, "/") && !strings.ContainsAny(exe, `\'`)
	if system == "windows" {
		drive := len(exe) > 3 && exe[1] == ':' && (exe[2] == '\\' || exe[2] == '/')
		// PowerShell reads curly quotes as quotes.
		whole = (drive || strings.HasPrefix(exe, `\\`)) && !strings.ContainsAny(exe, "\"%$`\u201c\u201d\u201e")
	}
	if !whole || len(exe) > longestExe || strings.ContainsFunc(exe, func(r rune) bool { return !unicode.IsPrint(r) }) {
		exe = "kakel"
	}
	return Place{Name: name, Exe: exe, OS: system}
}

func (p Place) quoted() string {
	path := p.Exe
	if path == "kakel" {
		// Plain in every shell, and cmd.exe would take single quotes as
		// part of the name.
		return path
	}
	if p.OS == "windows" {
		return `"` + strings.ReplaceAll(path, `"`, `\"`) + `"`
	}
	return `'` + strings.ReplaceAll(path, `'`, `'\''`) + `'`
}

func mcpConfig(exe string) string {
	inJSON := strings.ReplaceAll(strings.ReplaceAll(exe, `\`, `\\`), `"`, `\"`)
	return `{"mcpServers": {"kakel": {` + "\n" + `  "command": "` + inJSON + `",` + "\n" + `  "args": ["-mcp"]}}}`
}

// SetupToCopy is what adds the MCP server to h, run at p.
func (h Host) SetupToCopy(p Place) string {
	if h.Cmd != "" {
		return h.Cmd + " mcp add kakel -- " + p.quoted() + " -mcp"
	}
	return mcpConfig(p.Exe)
}

// setupForAgent is the part of the prompt that says how to add the
// server, for an agent that does not have its tools.
func (h Host) setupForAgent(p Place) string {
	if h.Cmd != "" {
		return "Ask the user to run this line and then start you again:\n\n  " + h.SetupToCopy(p)
	}
	where := h.ConfigAt
	if where == "" {
		where = "its MCP config"
	}
	lines := strings.Split(mcpConfig(p.Exe), "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return "Ask the user to put this in " + where + " and then start " + h.Called + " again:\n\n" + strings.Join(lines, "\n")
}

// Prompt is what the user pastes into the agent program h, running at p,
// with the share's code.
func (h Host) Prompt(code string, p Place) string {
	where := "running on this machine"
	if p.Name != "" {
		where = "running on another of their computers"
	}
	return fmt.Sprintf(`The user has shared terminal panes with you in kakel, a terminal
%s. You work in those panes through kakel's MCP
server, and the user watches everything you do.

That server runs on the machine you run on, on standard input and output
(stdio): it reaches the kakel there over the loopback address. If you do not
have kakel's tools, it has not been added here yet.

%s

This code is the only credential and it came from the user. Call
use_session_code with it before anything else. The answer lists the panes, and
every other tool takes a pane's name.

  %s

%s

The server's own instructions say how the tools work, and say this again.
`, where, h.setupForAgent(p), code, mcp.Short)
}

// OldSkills are where an earlier kakel wrote its skill: Claude Code's skills folder, and beside kakel's settings
// for the agent programs that have none.
func OldSkills() ([]string, error) {
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude != "" {
		dir, err := fromHome(claude)
		if err != nil {
			return nil, err
		}
		claude = dir
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		claude = filepath.Join(home, ".claude")
	}
	dir, err := settings.Dir()
	if err != nil {
		return nil, err
	}
	return []string{
		filepath.Join(claude, "skills", "kakel", "SKILL.md"),
		filepath.Join(dir, "skills", "kakel", "SKILL.md"),
	}, nil
}

// fromHome is a directory an agent program's own setting named, as an
// absolute path: a leading ~, and a relative path, are read from home,
// as the program reads its setting from its own home and not from
// wherever this window was started.
func fromHome(dir string) (string, error) {
	// Whole, or rooted on the current drive, as Windows reads a path
	// that starts with a slash: left alone rather than put under home.
	if filepath.IsAbs(dir) || (dir != "" && (dir[0] == '/' || dir[0] == '\\')) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(dir, "~"), string(filepath.Separator))
	rest = strings.TrimPrefix(rest, "/")
	return filepath.Join(home, rest), nil
}
