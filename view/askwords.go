package view

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// wordsGap is the room between the answers of a question with words to pick from.
var wordsGap = theme.Length("kakel.ask.words.gap", 8)

// wordsBody is the body of a question with words to pick from (app.Ask.Words): its
// text, and a button for each set of words under it.
type wordsBody struct {
	*widget.Flex
	form  *widget.Form
	picks []gunim.Node
}

// newWordsBody is the body of q, whose text is in form. pick takes the words
// picked.
func newWordsBody(q app.Ask, form *widget.Form, pick func(words string, u *gunim.UI)) *wordsBody {
	b := &wordsBody{form: form}
	for _, words := range q.Words {
		p := widget.NewButton(words)
		p.Wrap = true
		p.OnClick = func(u *gunim.UI) gunim.Intent { pick(words, u); return nil }
		b.picks = append(b.picks, p)
	}
	all := widget.Column(b.picks...)
	all.Cross, all.Gap = widget.CrossStretch, wordsGap
	b.Flex = widget.Column(form, all)
	b.Cross, b.Gap = widget.CrossStretch, widget.FormGap
	return b
}

// Focusables implements what a dialog asks its body for.
func (b *wordsBody) Focusables() []gunim.Node { return append(b.form.Focusables(), b.picks...) }
