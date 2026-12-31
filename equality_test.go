package hml

import (
	"strings"
	"testing"

	"github.com/croaky/is"
)

type testRole string

type testID [2]byte

func TestEqualityComparesByKind(t *testing.T) {
	is := is.New(t)
	locals := map[string]any{
		"role": testRole("admin"), "same": testRole("admin"),
		"safe": SafeString("admin"), "s": "admin",
		"i32": int32(7), "u": uint(7), "big": uint64(1 << 63),
		"id": testID{1, 2}, "id2": testID{1, 2}, "id3": testID{2, 1},
		"p": new(int64(7)), "ps": new("admin"),
	}
	for _, expr := range []string{
		`role == "admin"`, `role == same`, `safe == s`, `i32 == 7`, `u == 7`,
		`big == big`, `p == 7`, `p == i32`, `ps == s`, `id == id2`, `id != id3`, `id != nil`,
	} {
		is.Eq(mustRender(t, "- if "+expr+"\n  y\n", locals), "y\n")
		is.Eq(mustRender(t, "- if !("+expr+")\n  y\n", locals), "")
	}
}

func TestEqualityRefusesOperandsItCannotCompare(t *testing.T) {
	is := is.New(t)
	locals := map[string]any{
		"secret": "hunter2", "id": testID{1, 2}, "big": uint64(1 << 63),
		"list": []any{"a"}, "box": struct{ V any }{[]int{1}},
	}
	for _, expr := range []string{
		`secret == 1`, `secret != 1`, `id == "x"`, `id != "x"`, `big != 1`,
		`list == list`, `list != list`, `box == box`,
	} {
		tmpl, err := Parse("- if "+expr+"\n  y\n", "v.hml", nil)
		is.NoErr(err)
		_, err = tmpl.Render(locals, nil)
		is.HasErr(err)
		is.True(strings.Contains(err.Error(), "cannot compare"))
		is.True(!strings.Contains(err.Error(), "hunter2"))
	}
}
