// Package mathml converts TeX to MathML at build time with gomathgo.
package mathml

import (
	"fmt"

	"github.com/MohamedElashri/nida/internal/rendercache"
	"github.com/polestorm/gomathgo/formula"
)

var cache rendercache.Cache

// Error is TeX that the math renderer cannot parse.
type Error struct {
	TeX     string
	Display bool
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("math %s: %s", delimit(e.TeX, e.Display), e.Message)
}

// delimit writes TeX the way it appears in Markdown: $...$ inline and
// $$...$$ for display math.
func delimit(tex string, display bool) string {
	if display {
		return "$$" + tex + "$$"
	}
	return "$" + tex + "$"
}

// Render returns the TeX as a <math> element. Display math is a block
// element; inline math flows with the text.
func Render(tex string, display bool) (string, error) {
	key := "i" + tex
	if display {
		key = "d" + tex
	}
	if out, ok := cache.Get(key); ok {
		return out, nil
	}
	math, err := formula.MathML(tex, formula.Options{Display: display, Strict: true})
	if err != nil {
		return "", &Error{TeX: tex, Display: display, Message: err.Error()}
	}
	out := string(math)
	cache.Put(key, out)
	return out, nil
}
