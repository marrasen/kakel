package view

import (
	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/app"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// The window's side of sharing panes with an agent.

// setupDialog shows how to add kakel's MCP server to an agent
// program, at the kakel with device ID kakel, "" for this computer, and
// copies it.
func (w *Window) setupDialog(share string, host agenthost.Host, kakel string, at agenthost.Place, u *gunim.UI) {
	on := ""
	if at.Name != "" {
		on = " on " + at.Name
	}
	what := "Run this" + on + ", as one command line, then start " + host.Called + " again. It only writes the config."
	copyTitle := "Copy Command"
	if host.Cmd == "" {
		where := host.ConfigAt
		if where == "" {
			where = "its MCP config"
		}
		what = "Put this in " + where + on + ", beside any servers already there. Then start " + host.Called + " again."
		copyTitle = "Copy Config"
	}
	if at.Name != "" && at.Exe == "kakel" {
		// Its path is known once this kakel has been connected to it.
		what += " kakel has to be on the PATH there."
	}
	line := host.SetupToCopy(at)
	d := widget.NewDialog("Set Up " + host.Called + on)
	d.Body = widget.NewForm().Add("", widget.NewLabel(what)).Add("", widget.NewLabel(line))
	d.SetButtons("Close", "")
	d.AddAction(copyTitle, func(u *gunim.UI) gunim.Intent {
		u.Send(w, app.CopyAgentSetup{Share: share, Host: host.Name, Kakel: kakel})
		return nil
	})
	d.OnAccept, d.OnDismiss = widget.Sends(app.DialogClosed{}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}
