package hml

import (
	"errors"
	"strings"
	"testing"

	"github.com/croaky/is"
)

// fanOut returns a partial that renders itself once for each entry of a
// list that it inherits, so its work grows as 4^depth.
func fanOut(t *testing.T) (map[string]*Template, map[string]any) {
	return map[string]*Template{"n": mustParse(t, "- for x in xs\n  = render \"n\"\n")},
		map[string]any{"xs": []int{1, 2, 3, 4}}
}

func TestRenderStopsAtItsStepLimit(t *testing.T) {
	is := is.New(t)
	templates, locals := fanOut(t)
	ctx := NewContext(locals)
	ctx.SetMaxSteps(100)

	calls := 0
	var writer PartialWriter
	writer = func(name string, c *Context, w *strings.Builder) error {
		calls++
		return templates[name].RenderContextTo(w, c, writer)
	}
	var w strings.Builder
	err := templates["n"].RenderContextTo(&w, ctx, writer)
	is.True(errors.Is(err, ErrTooManySteps))
	is.True(calls <= 100)

	var fn PartialFunc
	fn = func(name string, c *Context) (string, error) { return templates[name].RenderContext(c, fn) }
	_, err = templates["n"].RenderContext(ctx, fn)
	is.True(errors.Is(err, ErrTooManySteps))
}

func TestStepLimitHoldsWhenAResolverDropsErrors(t *testing.T) {
	is := is.New(t)
	templates, locals := fanOut(t)
	ctx := NewContext(locals)
	ctx.SetMaxSteps(100)

	calls := 0
	var fn PartialFunc
	fn = func(name string, c *Context) (string, error) {
		calls++
		s, _ := templates[name].RenderContext(c, fn)
		return s, nil
	}
	_, err := templates["n"].RenderContext(ctx, fn)
	is.True(errors.Is(err, ErrTooManySteps))
	is.True(calls <= 100)
}

func TestStepLimitStartsAgainForEachRender(t *testing.T) {
	is := is.New(t)
	tmpl := mustParse(t, "- for x in xs\n  a\n")
	ctx := NewContext(map[string]any{"xs": []int{1, 2, 3}})
	ctx.SetMaxSteps(3)
	for range 3 {
		got, err := tmpl.RenderContext(ctx, nil)
		is.NoErr(err)
		is.Eq(got, "a\na\na\n")
	}
}

func TestWidePageRendersUnderTheDefaultLimit(t *testing.T) {
	is := is.New(t)
	rows := make([]int, 100_000)
	_, err := mustParse(t, "- for x in xs\n  a\n").Render(map[string]any{"xs": rows}, nil)
	is.NoErr(err)
}

func TestDepthErrorIsTellable(t *testing.T) {
	is := is.New(t)
	templates := map[string]*Template{"loop": mustParse(t, "= render \"loop\"\n")}
	var w strings.Builder
	err := templates["loop"].RenderContextTo(&w, NewContext(nil), resolverFor(t, templates))
	is.True(errors.Is(err, ErrPartialDepth))
}

func TestMissingChildFieldIsNotTheAncestorList(t *testing.T) {
	is := is.New(t)
	templates := map[string]*Template{"n": mustParse(t, "- for c in node.children\n  = render \"n\", node: c\n")}
	root := map[string]any{"children": []any{map[string]any{}}}
	var w strings.Builder
	err := templates["n"].RenderContextTo(&w, NewContext(map[string]any{"node": root}), resolverFor(t, templates))
	is.HasErr(err)
	is.True(strings.Contains(err.Error(), `undefined field "children"`))
}
