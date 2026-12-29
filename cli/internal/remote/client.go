package remote

import (
	"context"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Client is the registry and executor box commands share (a sudo password typed too), given to each command group.
type Client struct {
	res  *Resolver
	exec Executor
}

func NewClient(res *Resolver) *Client {
	return &Client{res: res}
}

func (c *Client) Resolver() *Resolver { return c.res }

func (c *Client) Box(name string) (Box, error) {
	reg, err := c.res.Registry()
	if err != nil {
		return Box{}, err
	}
	box, ok := reg.Get(name)
	if !ok {
		return Box{}, fmt.Errorf("unknown box %q. Run abox list to see the registered boxes", name)
	}
	return box, nil
}

func (c *Client) Boxes() ([]Box, error) {
	reg, err := c.res.Registry()
	if err != nil {
		return nil, err
	}
	return reg.Boxes(), nil
}

// Exec runs req on its box: with its origin's options before the verb and the answer shown as its origin shows it
// (Request.From).
func (c *Client) Exec(ctx context.Context, s sys.Session, req Request) (Outcome, error) {
	req, s, done := req.fromOrigin(s)
	defer done()
	return c.exec.Exec(ctx, s, req)
}

// Stream is Exec with the box's standard output written to sink.
func (c *Client) Stream(ctx context.Context, s sys.Session, req Request, sink io.Writer) error {
	req, s, done := req.fromOrigin(s)
	defer done()
	return c.exec.Stream(ctx, s, req, sink)
}

// UseKeeper lets typed sudo passwords outlive the command (the sudo agent); main sets it, tests choose.
func (c *Client) UseKeeper(k Keeper) { c.exec.keeper = k }

func (c *Client) Preflight(ctx context.Context, s sys.Session, box Box) (Platform, error) {
	return c.exec.Preflight(ctx, s, box)
}

func (c *Client) Stage(ctx context.Context, s sys.Session, box Box, tree Tree) (string, error) {
	return c.exec.Stage(ctx, s, box, tree)
}

func (c *Client) Unstage(ctx context.Context, s sys.Session, box Box, dir string) error {
	return c.exec.Unstage(ctx, s, box, dir)
}

// Remove takes a box off this machine's registry and forgets its sudo password. The box itself is not changed.
func (c *Client) Remove(name string) error {
	if err := c.res.Change(func(reg *Registry) error { return reg.Remove(name) }); err != nil {
		return err
	}
	c.exec.drop(Box{Name: name})
	return nil
}

// PurgeKept is PurgeKept for a client that may hold the box's sudo password itself.
func (c *Client) PurgeKept(s sys.Session, name string) (bool, error) {
	c.exec.drop(Box{Name: name})
	return PurgeKept(s, name)
}
