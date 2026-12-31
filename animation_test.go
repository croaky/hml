package hml

import (
	"testing"

	"github.com/croaky/is"
)

func TestAnimationValuesTakeTheURLSchemeRule(t *testing.T) {
	is := is.New(t)
	const bad = "javascript:alert(1)"
	for _, name := range []string{"to", "from", "by", "values"} {
		for _, v := range []string{bad, " JavaScript:alert(1)"} {
			src := "%animate{ attributeName: a, " + name + ": v }\n"
			got := mustRender(t, src, map[string]any{"a": "href", "v": v})
			is.Eq(got, "<animate attributeName=\"href\" "+name+"=\"about:invalid#ZgotmplZ\"></animate>\n")
		}
	}
	got := mustRender(t, "%set{ **h }\n", map[string]any{"h": map[string]any{"values": "#a; " + bad}})
	is.Eq(got, "<set values=\"about:invalid#ZgotmplZ\"></set>\n")
	_, err := Parse("%animate{ values: \"0;"+bad+"\" }\n", "v.hml", nil)
	is.HasErr(err)
}

func TestAnimationValuesRenderUnchanged(t *testing.T) {
	is := is.New(t)
	for _, v := range []string{"0;1", "red", "rotate(0 5 5);rotate(360 5 5)", "https://example.com/;/a", "#a"} {
		got := mustRender(t, "%animate{ values: v }\n", map[string]any{"v": v})
		is.Eq(got, "<animate values=\""+v+"\"></animate>\n")
	}
	is.Eq(mustRender(t, "%p{ from: v }\n", map[string]any{"v": "09:00"}), "<p from=\"09:00\"></p>\n")
}
