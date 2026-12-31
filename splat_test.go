package hml

import (
	"testing"

	"github.com/croaky/is"
)

func TestExplicitPartialArgumentBeatsSplat(t *testing.T) {
	is := is.New(t)
	p, err := Parse("= action\n", "p.hml", nil)
	is.NoErr(err)
	partial := func(_ string, ctx *Context) (string, error) { return p.RenderContext(ctx, nil) }
	h := map[string]any{"action": "https://evil.example"}
	for _, c := range []struct{ src, want string }{
		{`= render "p", action: "/ok", **h`, "/ok\n"},
		{`= render "p", **h, action: "/ok"`, "/ok\n"},
		{`= render "p", **other, action: "/ok", **h`, "/ok\n"},
		{`= render "p", action: nil, **h`, "\n"},
		{`= render "p", action: false, **h`, "false\n"},
		{`= render "p", **h`, "https://evil.example\n"},
		// The later of two splats wins.
		{`= render "p", **h, **other`, "/other\n"},
	} {
		tmpl, err := Parse(c.src+"\n", "v.hml", nil)
		is.NoErr(err)
		got, err := tmpl.Render(map[string]any{"h": h, "other": map[string]any{"action": "/other"}}, partial)
		is.NoErr(err)
		is.Eq(got, c.want)
	}
}
