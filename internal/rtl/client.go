// Package rtl is a read-only client for the RTLPlayground switch firmware
// web API (https://github.com/logicog/RTLPlayground).
package rtl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrAuth is returned when the switch rejects the password.
var ErrAuth = errors.New("authentication failed")

const sessionCookie = "session"

// Client talks to a single switch. The firmware runs on a small
// microcontroller serving one connection at a time, so callers must not issue
// requests concurrently; Client serialises them with a mutex anyway.
type Client struct {
	baseURL  *url.URL
	password string
	http     *http.Client

	mu      sync.Mutex
	session string
}

// NewClient creates a client. target is "host", "host:port" or a full URL.
func NewClient(target, password string, timeout time.Duration) (*Client, error) {
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("invalid target %q: %w", target, err)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return &Client{
		baseURL:  u,
		password: password,
		http: &http.Client{
			Timeout: timeout,
			// Never follow redirects: /login answers 302 + Set-Cookie and
			// following it would download the whole UI from the MCU.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DisableKeepAlives:   true, // firmware closes every connection
				MaxConnsPerHost:     1,
				TLSHandshakeTimeout: timeout,
			},
		},
	}, nil
}

// Target returns the switch base URL.
func (c *Client) Target() string { return c.baseURL.String() }

// Lock serialises a whole scrape against the device.
func (c *Client) Lock()   { c.mu.Lock() }
func (c *Client) Unlock() { c.mu.Unlock() }

func (c *Client) url(path string) string {
	u := *c.baseURL
	p, q, _ := strings.Cut(path, "?")
	u.Path += p
	u.RawQuery = q
	return u.String()
}

// login obtains a new session cookie. Caller must hold c.mu.
func (c *Client) login(ctx context.Context) error {
	form := url.Values{"pwd": {c.password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/login"), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	for _, ck := range resp.Cookies() {
		if ck.Name == sessionCookie && ck.Value != "" {
			c.session = ck.Value
			return nil
		}
	}
	return ErrAuth
}

// GetJSON fetches path and decodes it into v, logging in (again) if needed.
// Caller must hold the lock (see Lock).
func (c *Client) GetJSON(ctx context.Context, path string, v any) error {
	if c.session == "" {
		if err := c.login(ctx); err != nil {
			return err
		}
	}
	status, body, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized || status == http.StatusFound || status == http.StatusForbidden {
		c.session = ""
		if err := c.login(ctx); err != nil {
			return err
		}
		status, body, err = c.get(ctx, path)
		if err != nil {
			return err
		}
	}
	if status != http.StatusOK {
		return fmt.Errorf("GET %s: unexpected status %d", path, status)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: decode: %w", path, err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(path), nil)
	if err != nil {
		return 0, nil, err
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.session})
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("GET %s: read: %w", path, err)
	}
	return resp.StatusCode, body, nil
}

// Typed helpers. All require the lock to be held.

func (c *Client) Information(ctx context.Context) (Information, error) {
	var v Information
	return v, c.GetJSON(ctx, "/information.json", &v)
}

func (c *Client) Ports(ctx context.Context) ([]Port, error) {
	var v []Port
	return v, c.GetJSON(ctx, "/ports.json", &v)
}

func (c *Client) Traffic(ctx context.Context) ([]Traffic, error) {
	var v []Traffic
	return v, c.GetJSON(ctx, "/traffic.json", &v)
}

func (c *Client) Counters(ctx context.Context, port int) ([]Hex, error) {
	var v []Hex
	return v, c.GetJSON(ctx, "/counters.json?port="+strconv.Itoa(port), &v)
}

func (c *Client) Bandwidth(ctx context.Context) ([]Bandwidth, error) {
	var v []Bandwidth
	return v, c.GetJSON(ctx, "/bandwidth.json", &v)
}

func (c *Client) STP(ctx context.Context) (STP, error) {
	var v STP
	return v, c.GetJSON(ctx, "/stp.json", &v)
}

func (c *Client) STPCounters(ctx context.Context) (STPCounters, error) {
	var v STPCounters
	return v, c.GetJSON(ctx, "/stpcnt.json", &v)
}

func (c *Client) Storm(ctx context.Context) ([]Storm, error) {
	var v []Storm
	return v, c.GetJSON(ctx, "/storm.json", &v)
}

func (c *Client) Mirror(ctx context.Context) (Mirror, error) {
	var v Mirror
	return v, c.GetJSON(ctx, "/mirror.json", &v)
}

func (c *Client) LLDP(ctx context.Context) (LLDP, error) {
	var v LLDP
	return v, c.GetJSON(ctx, "/lldp.json", &v)
}

func (c *Client) LAG(ctx context.Context) (LAGs, error) {
	var v LAGs
	return v, c.GetJSON(ctx, "/lag.json", &v)
}

func (c *Client) Isolation(ctx context.Context) ([]Isolation, error) {
	var v []Isolation
	return v, c.GetJSON(ctx, "/isolation.json", &v)
}

func (c *Client) EEE(ctx context.Context) ([]EEE, error) {
	var v []EEE
	return v, c.GetJSON(ctx, "/eee.json", &v)
}

func (c *Client) VLANList(ctx context.Context) (VLANList, error) {
	var v VLANList
	return v, c.GetJSON(ctx, "/vlanlist.json", &v)
}

func (c *Client) VLAN(ctx context.Context, vid int) (VLAN, error) {
	var v VLAN
	return v, c.GetJSON(ctx, "/vlan.json?vid="+strconv.Itoa(vid), &v)
}
