package link

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

const root = "/api/ground-control"

// Client makes the requests to CloudReady. They only go to the server in the settings.
type Client struct {
	server     string
	credential string
	version    string
	http       *http.Client
}

// NewClient has no credential during the setup.
func NewClient(server, credential, version string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true // a compressed answer could hold back events
	return &Client{server, credential, version, &http.Client{
		Transport: transport,
		// CloudReady never sends anyone elsewhere. The credential must not end up there.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) post(ctx context.Context, path string, body []byte) (*http.Response, error) {
	return c.do(ctx, http.MethodPost, path, body)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.server+root+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.credential != "" {
		request.Header.Set("Authorization", "Bearer "+c.credential)
	}
	request.Header.Set("User-Agent", "ground-control/"+c.version)
	answer, err := c.http.Do(request)
	var why *url.Error
	if errors.As(err, &why) { // people see this, and don't need the address of the request
		err = fmt.Errorf("CloudReady can't be reached: %w", why.Err)
	}
	return answer, err
}

// ---- Setting up

var (
	// ErrKey says that the setup key is unknown, used or over.
	ErrKey = errors.New("the setup key doesn't work any more. It works once, for 10 minutes: copy a new command in CloudReady")
	// ErrBusy says that CloudReady wants to be left alone for a moment.
	ErrBusy = errors.New("CloudReady says that it is too much. Try again in a minute")
)

const setupTime = 30 * time.Second

// Look says whose setup key this is.
func (c *Client) Look(ctx context.Context, key string) (protocol.Looked, error) {
	return plain[protocol.Look, protocol.Looked](ctx, c, http.MethodPost, "/setup/look", &protocol.Look{Key: key})
}

// Connect uses the setup key up. When the answer gets lost, it sends the same again, and CloudReady gives the same answer.
func (c *Client) Connect(ctx context.Context, m protocol.Connect) error {
	for tries := 1; ; tries++ {
		_, err := plain[protocol.Connect, protocol.ConnectedAs](ctx, c, http.MethodPost, "/setup", &m)
		var final *refused
		if err == nil || tries == 4 || errors.Is(err, ErrKey) || errors.Is(err, ErrBusy) || errors.As(err, &final) && final.status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(tries) * time.Second):
		}
	}
}

// Products are those of the account that can have a folder here.
func (c *Client) Products(ctx context.Context) (protocol.Products, error) {
	return plain[protocol.Look, protocol.Products](ctx, c, http.MethodGet, "/products", nil)
}

// LogOut ends the credential. It is fine when that had happened before.
func (c *Client) LogOut(ctx context.Context) error {
	ctx, done := context.WithTimeout(ctx, setupTime)
	defer done()
	answer, err := c.do(ctx, http.MethodDelete, "/computer", nil)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusNoContent && answer.StatusCode != http.StatusUnauthorized {
		return &refused{answer.StatusCode}
	}
	return nil
}

type refused struct{ status int }

func (r *refused) Error() string { return fmt.Sprintf("CloudReady answered with %d", r.status) }

func plain[Asks, Gets protocol.Plain](ctx context.Context, c *Client, method, path string, asks *Asks) (Gets, error) {
	var none Gets
	var body []byte
	if asks != nil {
		var err error
		if body, err = protocol.WritePlain(*asks); err != nil {
			return none, err
		}
	}
	ctx, done := context.WithTimeout(ctx, setupTime)
	defer done()
	answer, err := c.do(ctx, method, path, body)
	if err != nil {
		return none, err
	}
	defer answer.Body.Close()
	data, err := io.ReadAll(io.LimitReader(answer.Body, protocol.MaxFromComputer+1))
	if err != nil {
		return none, err
	}
	switch answer.StatusCode {
	case http.StatusOK:
		return protocol.ReadPlain[Gets](data)
	case http.StatusUnauthorized:
		return none, ErrLoggedOut
	case http.StatusNotFound:
		return none, ErrKey
	case http.StatusTooManyRequests:
		return none, ErrBusy
	}
	return none, &refused{answer.StatusCode}
}
