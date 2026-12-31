package hml

import (
	"errors"
	"strings"
	"sync/atomic"
)

// DefaultMaxSteps is the most steps one render takes. A step is one
// partial call or one loop iteration. See Context.SetMaxSteps.
const DefaultMaxSteps = 1_000_000

// ErrTooManySteps is the error of a render that passes its step limit.
var ErrTooManySteps = errors.New("render takes too many partial calls and loop iterations")

// ErrPartialDepth is the error of a render that nests partials too far.
var ErrPartialDepth = errors.New("partials nest deeper")

// budget counts the steps that remain in one render. Every Context of
// that render shares it, so fan-out cannot multiply past the limit. The
// count only falls, so each step after the first refusal fails too.
type budget struct{ left atomic.Int64 }

func (b *budget) spend(n int) error {
	if b != nil && b.left.Add(-int64(n)) < 0 {
		return ErrTooManySteps
	}
	return nil
}

// SetMaxSteps sets the step limit of each render that starts from c or
// from a child that c makes later. n below 1 gives DefaultMaxSteps.
func (c *Context) SetMaxSteps(n int) { c.maxSteps = n }

// render renders the template. The first template of a render gets a
// new budget on a copy of ctx, so an app can render one Context again.
// It also reports a spent budget that a resolver did not return.
func (t *Template) render(w *strings.Builder, ctx *Context, partialFn PartialWriter) error {
	if ctx.budget != nil {
		return renderNodes(t.nodes, w, ctx, partialFn, t.path)
	}
	root := &struct {
		ctx Context
		b   budget
	}{ctx: *ctx}
	root.ctx.budget = &root.b
	limit := ctx.maxSteps
	if limit < 1 {
		limit = DefaultMaxSteps
	}
	root.b.left.Store(int64(limit))
	if err := renderNodes(t.nodes, w, &root.ctx, partialFn, t.path); err != nil {
		return err
	}
	return root.b.spend(0)
}
