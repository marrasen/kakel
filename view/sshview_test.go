package view

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"
)

// texts are the words of every label under n.
func texts(n gunim.Node) []string {
	var out []string
	if l, ok := n.(*widget.Label); ok {
		out = append(out, l.Text)
	}
	if c, ok := n.(gunim.Composite); ok {
		for _, k := range c.Children() {
			out = append(out, texts(k)...)
		}
	}
	return out
}
