package hml

import (
	"math"
	"strings"
	"testing"

	"github.com/croaky/is"
)

// An app can write a render error to its client, so the error must not
// hold the value of a local.
func TestRenderErrorOmitsLocalValues(t *testing.T) {
	const marker = "s3cret marker"

	cases := []struct {
		name   string
		src    string
		locals map[string]any
		secret string
		want   string
	}{
		{"string ordered against number", "- if q > limit\n  yes\n", map[string]any{"q": "abc", "limit": 987654321}, "987654321", "cannot compare string > int"},
		{"nil ordered against number", "- if q <= limit\n  yes\n", map[string]any{"q": nil, "limit": 987654321}, "987654321", "cannot compare <nil> <= int"},
		{"number ordered against map", "- if q < limit\n  yes\n", map[string]any{"q": 1, "limit": map[string]any{"k": marker}}, marker, "cannot compare int < map[string]interface {}"},
		{"splat key", "%p{**h}\n", map[string]any{"h": map[string]any{marker: 1}}, marker, "splat key is not an attribute name"},
		{"JSON encoding", ":javascript\n  f(#{v});\n", map[string]any{"v": map[string]any{marker: math.NaN()}}, marker, "cannot encode map[string]interface {} as JSON"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			is := is.New(t)
			_, err := mustParse(t, c.src).Render(c.locals, nil)
			is.HasErr(err)
			is.True(strings.Contains(err.Error(), c.want))
			is.True(!strings.Contains(err.Error(), c.secret))
		})
	}
}

// A partial name can come from a local, so the depth error names the
// render call as the template writes it.
func TestPartialDepthErrorOmitsNameFromLocal(t *testing.T) {
	is := is.New(t)
	tmpl := mustParse(t, "= render name\n")
	var partial PartialWriter
	partial = func(_ string, ctx *Context, b *strings.Builder) error {
		return tmpl.RenderContextTo(b, ctx, partial)
	}
	var b strings.Builder
	err := tmpl.RenderContextTo(&b, NewContext(map[string]any{"name": "s3cret"}), partial)
	is.HasErr(err)
	is.True(strings.Contains(err.Error(), "partials nest deeper than"))
	is.True(!strings.Contains(err.Error(), "s3cret"))
}
