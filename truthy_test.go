package hml

import (
	"testing"

	"github.com/croaky/is"
)

type testFlag bool

func TestNamedBoolTruthiness(t *testing.T) {
	is := is.New(t)
	for _, c := range []struct {
		src  string
		flag testFlag
		want string
	}{
		{"- if f && ok\n  yes\n", false, ""},
		{"- if (f || no) && ok\n  yes\n", false, ""},
		{"- if !(f && ok)\n  yes\n", false, "yes\n"},
		{"%p{ \"data-x\": f && \"on\" }\n", false, "<p></p>\n"},
		{"%p{ \"data-x\": f && \"on\" }\n", true, "<p data-x=\"on\"></p>\n"},
		{"%p{ \"data-x\": f || \"off\" }\n", false, "<p data-x=\"off\"></p>\n"},
		{"= render \"p\", x: f && \"on\"\n", false, "false\n"},
		{"= render \"p\", x: f && \"on\"\n", true, "on\n"},
	} {
		tmpl, err := Parse(c.src, "v.hml", nil)
		is.NoErr(err)
		got, err := tmpl.Render(map[string]any{"f": c.flag, "ok": true, "no": false}, func(_ string, ctx *Context) (string, error) {
			p, err := Parse("= x\n", "p.hml", nil)
			is.NoErr(err)
			return p.RenderContext(ctx, nil)
		})
		is.NoErr(err)
		is.Eq(got, c.want)
	}
}
