package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Caller asks the gateway's own routes as the person's account (abox push in a session, abox gateway draft): HTTP
// Basic with the account and the secret from its ~/.git-credentials. Base is "http://ADDR" (a test's server).
type Caller struct {
	Base   string
	User   string
	Secret []byte
	// InSession: the person runs it in a session, where sudo is not theirs; its hints name their computer.
	InSession bool
}

// BoxCaller is the box's gateway, asked as user with secret.
func BoxCaller(user string, secret []byte) Caller {
	return Caller{Base: "http://" + box.GatewayAddr(), User: user, Secret: secret, InSession: true}
}

const callerAnswerMax = 8 << 10

func (c Caller) do(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.SetBasicAuth(c.User, string(c.Secret))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if c.InSession {
			return 0, nil, fmt.Errorf("%w. %s", box.ErrGatewayNoAnswer, fromHome)
		}
		return 0, nil, fmt.Errorf("%w. Run sudo abox doctor to see why", box.ErrGatewayNoAnswer)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, callerAnswerMax))
	return resp.StatusCode, answer, nil
}

// firstLine is a refusal's text: its first line (without the "abox: " git's lines start with), else the status.
func firstLine(answer []byte, status int) string {
	if words := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(string(answer), "\n", 2)[0], "abox: ")); words != "" {
		return words
	}
	return http.StatusText(status)
}

// Draft opens a draft change of in.Head (or finds the one open: Existing).
func (c Caller) Draft(ctx context.Context, in DraftRequest) (DraftAnswer, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return DraftAnswer{}, err
	}
	status, answer, err := c.do(ctx, http.MethodPost, box.GatewayDraftPath, data)
	if err != nil {
		return DraftAnswer{}, err
	}
	if status != http.StatusOK {
		return DraftAnswer{}, fmt.Errorf("the gateway refused the draft: %s", firstLine(answer, status))
	}
	var out DraftAnswer
	if json.Unmarshal(answer, &out) != nil || out.URL == "" {
		return DraftAnswer{}, errors.New("the gateway's answer names no draft")
	}
	return out, nil
}

// Access asks whether the box's credential can push to slug (and open changes, with change). A host's failure is a
// *sys.RepoHostError (its kind, hint and retry_after); an unconfigured slug box.ErrGatewayNoRepo.
func (c Caller) Access(ctx context.Context, slug string, change bool) (AccessAnswer, error) {
	path := box.GatewayAccessPath + slug
	if change {
		path += "?change=1"
	}
	status, answer, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return AccessAnswer{}, err
	}
	switch status {
	case http.StatusOK:
		var out AccessAnswer
		if json.Unmarshal(answer, &out) != nil {
			return AccessAnswer{}, errors.New("the gateway's access answer is not JSON")
		}
		return out, nil
	case http.StatusNotFound:
		return AccessAnswer{}, box.ErrGatewayNoRepo
	case http.StatusBadGateway:
		var e AccessError
		if json.Unmarshal(answer, &e) == nil && e.Error != "" {
			return AccessAnswer{}, &sys.RepoHostError{Op: "access", Status: status, Kind: e.Kind, Text: e.Error, Hint: e.Hint,
				RetryAfter: time.Duration(e.RetryAfter) * time.Second}
		}
	}
	return AccessAnswer{}, fmt.Errorf("the gateway refused the access read: %s", firstLine(answer, status))
}
