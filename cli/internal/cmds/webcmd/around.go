package webcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
)

// around is what a link tells a page of this machine's other boxes: which ones answer now, and which left data here.
// It is found while the login runs.
type around struct {
	done  chan struct{}
	seen  int64
	reach map[string]remote.Reach
	kept  []string
}

// lookAround starts the check. name is the box of the page, which answers.
func (w *web) lookAround(ctx context.Context, e *cli.Env, name string) *around {
	boxes, _ := w.client.Boxes()
	var others []remote.Box
	for _, b := range boxes {
		if b.Name != name {
			others = append(others, b)
		}
	}
	a := &around{done: make(chan struct{}), seen: e.Now().Unix()}
	go func() {
		defer close(a.done)
		a.kept = remote.Kept(e.Session)
		a.reach = remote.ReachAll(ctx, e.Session, others)
	}()
	return a
}

// keys: the fragment's part for listed, the boxes that the link names. seen says that the boxes were checked, and when.
func (a *around) keys(listed []string) string {
	<-a.done
	var off, unsure []string
	for _, name := range listed {
		switch state, checked := a.reach[name]; {
		case checked && state == remote.ReachNo:
			off = append(off, name)
		case checked && state == remote.ReachUnknown:
			unsure = append(unsure, name)
		}
	}
	out := fmt.Sprintf("&seen=%d", a.seen)
	for _, key := range []struct {
		name  string
		boxes []string
	}{{"off", off}, {"unsure", unsure}, {"kept", a.kept}} {
		if len(key.boxes) > 0 {
			out += "&" + key.name + "=" + strings.Join(key.boxes, ",")
		}
	}
	return out
}

// fragment is what the link tells the page: its box, the registered boxes and what is known of them, and the switch
// service.
func (w *web) fragment(name string, local int, sw *switcher, others *around) string {
	boxes, _ := w.client.Boxes()
	var listed, names []string
	for _, b := range boxes {
		port := b.WebPort
		if b.Name == name {
			port = local
		}
		if port != 0 {
			listed = append(listed, fmt.Sprintf("%s:%d", b.Name, port))
			names = append(names, b.Name)
		}
	}
	out := "box=" + name
	if len(listed) > 0 {
		out += "&boxes=" + strings.Join(listed, ",")
	}
	out += others.keys(names)
	if sw != nil {
		out += fmt.Sprintf("&switch=%d/%s", sw.port, sw.token)
	}
	return out
}
