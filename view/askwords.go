package view

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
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
	// came is when it first stood in its window.
	came time.Time
}

// wordsSoon is how long after the question came a click picks nothing: the question
// comes by itself, and a click then was meant for what stood there before.
const wordsSoon = 700 * time.Millisecond

// newWordsBody is the body of q, whose text is in form. pick takes the words
// picked.
func newWordsBody(q app.Ask, form *widget.Form, pick func(words string, u *gunim.UI)) *wordsBody {
	b := &wordsBody{form: form}
	for _, words := range q.Words {
		p := widget.NewButton(words)
		p.Wrap = true
		p.OnClick = func(u *gunim.UI) gunim.Intent {
			if !b.came.IsZero() && u.Now().Sub(b.came) >= wordsSoon {
				pick(words, u)
			}
			return nil
		}
		b.picks = append(b.picks, p)
	}
	all := widget.Column(b.picks...)
	all.Cross, all.Gap = widget.CrossStretch, wordsGap
	b.Flex = widget.Column(form, all)
	b.Cross, b.Gap = widget.CrossStretch, widget.FormGap
	return b
}

// Layout implements [gunim.Node].
func (b *wordsBody) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	if b.came.IsZero() {
		b.came = f.Now
	}
	return b.Flex.Layout(c, f, kids)
}

// Focusables implements what a dialog asks its body for.
func (b *wordsBody) Focusables() []gunim.Node { return append(b.form.Focusables(), b.picks...) }
