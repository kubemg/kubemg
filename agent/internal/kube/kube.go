// Package kube is the agent's client for its own cluster's API server.
//
// It deliberately does not use client-go: the agent forwards opaque HTTP calls
// and never decodes a Kubernetes object, so the entire typed API surface would
// be dead weight in a binary whose whole selling point is that it is small.
package kube

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/kubemg/kubemg/agent/internal/protocol"
)

// In-cluster service account paths, mounted by the kubelet.
const (
	tokenPath     = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	caPath        = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	namespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

// DefaultAPIURL is the in-cluster address of the API server.
const DefaultAPIURL = "https://kubernetes.default.svc"

// MaxResponseBody is the default cap on what the agent will relay back from the
// API server, so a runaway response cannot push the pod past its memory limit —
// or, sent in parts, hold the tunnel for longer than one list is worth.
//
// It is also the most a response may be when the server does not take parts: an
// older server gets the whole body on one frame, and this is what that frame was
// always sized for. The configurable cap below applies to responses sent in
// parts.
const MaxResponseBody = 8 << 20

// The agent's own cap, `KUBEMG_MAX_RESPONSE_BYTES`, stays within these. It is
// the most this agent will ever send; what it does send is the lower of it and
// the ceiling the server announces (EffectiveLimit), so raising the server's
// setting is enough and this one only holds an agent back. The floor is the
// default, because a cap below it would apply to the parts path alone: a
// response sent whole is held to MaxResponseBody regardless.
const (
	MinResponseLimit = MaxResponseBody
	MaxResponseLimit = 64 << 20
)

// EffectiveLimit is the most a response may be on one connection: the agent's
// own cap or the ceiling the server announced in its welcome, whichever is
// lower. A server that announced none, which includes every server that
// predates the field, leaves the default.
func EffectiveLimit(own, announced int) int {
	if announced <= 0 {
		announced = MaxResponseBody
	}
	return min(own, announced)
}

// ParseResponseLimit reads the agent's own cap from its setting. Empty is the
// highest, so the server's ceiling alone decides. A value that is not a whole
// number of bytes inside the allowed range is an error rather than a fallback:
// a typo that quietly leaves the cap where it was looks like the setting does
// nothing.
func ParseResponseLimit(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return MaxResponseLimit, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("KUBEMG_MAX_RESPONSE_BYTES %q is not a whole number of bytes", raw)
	}
	if value < MinResponseLimit || value > MaxResponseLimit {
		return 0, fmt.Errorf("KUBEMG_MAX_RESPONSE_BYTES %d is outside %d to %d bytes (%d to %d MiB)",
			value, MinResponseLimit, MaxResponseLimit, MinResponseLimit>>20, MaxResponseLimit>>20)
	}
	return int(value), nil
}

// TooLargeMessage is what a caller reads when a response passes the cap. It
// names the setting, so the person who sees it knows what to change.
func TooLargeMessage(limit int) string {
	return fmt.Sprintf("%s (limit %d MiB; raise KUBEMG_TUNNEL_MAX_RESPONSE_BYTES on the server, "+
		"or ask for fewer objects at a time)", ErrResponseTooLarge.Error(), limit>>20)
}

// RequestTimeout bounds one proxied call from request to last body byte. It sits
// under the bastion's own 60s so the agent's answer — even "timed out" — still
// arrives while somebody is waiting for it.
const RequestTimeout = 55 * time.Second

// ErrResponseTooLarge is a response past MaxResponseBody.
var ErrResponseTooLarge = errors.New("response from the API server is too large to tunnel")

// Client talks to the local Kubernetes API server as the agent's own service
// account.
type Client struct {
	baseURL string
	http    *http.Client
	// stream is the same transport without an overall timeout. A watch that is
	// deliberately quiet for an hour is not a stuck request, and the 55s
	// deadline on the ordinary client would kill it.
	stream *http.Client
	// dialer upgrades to a WebSocket for exec and attach sessions.
	dialer *websocket.Dialer
	// tls is retained so the dialer and both clients share one configuration.
	tls *tls.Config
	// tokenPath is the path to the projected service account token file.
	tokenPath string
	// maxBody is the cap on a response sent in parts. See ResponseLimit.
	maxBody int

	tokenMu    sync.Mutex
	tokenValue string
	tokenMtime time.Time
}

// Options configure the client.
type Options struct {
	// APIURL defaults to DefaultAPIURL.
	APIURL string
	// InsecureSkipVerify is for running the agent outside a cluster during
	// development. It is never what you want in production.
	InsecureSkipVerify bool
	// TokenPath and CAPath default to the in-cluster mount points.
	TokenPath string
	CAPath    string
	// MaxResponseBody is the agent's own cap on a response relayed in parts.
	// Zero is the default, MaxResponseBody; ParseResponseLimit reads it from
	// the environment.
	MaxResponseBody int
}

// New builds a client for the local API server.
func New(opts Options) (*Client, error) {
	if opts.APIURL == "" {
		opts.APIURL = DefaultAPIURL
	}
	if opts.TokenPath == "" {
		opts.TokenPath = tokenPath
	}
	if opts.CAPath == "" {
		opts.CAPath = caPath
	}
	if opts.MaxResponseBody == 0 {
		opts.MaxResponseBody = MaxResponseBody
	}
	if opts.MaxResponseBody < MinResponseLimit || opts.MaxResponseBody > MaxResponseLimit {
		return nil, fmt.Errorf("response cap %d is outside %d to %d bytes", opts.MaxResponseBody, MinResponseLimit, MaxResponseLimit)
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if opts.InsecureSkipVerify {
		tlsConfig.InsecureSkipVerify = true
	} else {
		pem, err := os.ReadFile(opts.CAPath)
		if err != nil {
			return nil, fmt.Errorf("read cluster CA from %s: %w", opts.CAPath, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("cluster CA at %s is not valid PEM", opts.CAPath)
		}
		tlsConfig.RootCAs = pool
	}

	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
		// The API server is the only host this client ever dials, so the
		// per-host ceiling *is* the pool. At 16 it was below what a dozen people
		// browsing at once produce, and past the ceiling nothing is reused:
		// every request pays a fresh TLS handshake to the API server, which
		// shows up as latency nobody can attribute to a pool size.
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}

	return &Client{
		baseURL:   strings.TrimRight(opts.APIURL, "/"),
		tokenPath: opts.TokenPath,
		maxBody:   opts.MaxResponseBody,
		tls:       tlsConfig,
		http:      &http.Client{Timeout: RequestTimeout, Transport: transport},
		// No Timeout: the caller's context is what ends a stream.
		stream: &http.Client{Transport: transport},
		dialer: &websocket.Dialer{
			TLSClientConfig:  tlsConfig,
			HandshakeTimeout: 20 * time.Second,
			// Every message has to leave as one frame. gorilla splits a message
			// longer than its write buffer into continuation frames, and the API
			// server's exec endpoint reads each frame as a message of its own —
			// so at the 4 KiB default, a stdin write past it lost everything after
			// its first 4095 bytes, silently. client-go sizes its buffer for the
			// same reason. The pool holds a buffer this large only while a message
			// is being written, not for the life of every session.
			WriteBufferSize: protocol.MaxSessionMessage,
			WriteBufferPool: &sync.Pool{},
		},
	}, nil
}

// Namespace reports the namespace the agent is running in.
func Namespace() string {
	raw, err := os.ReadFile(namespacePath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// Do replays a proxied request against the API server. The caller's headers
// arrive already sanitised by the bastion — including the impersonation headers
// that decide who this call acts as — so the agent adds only its own bearer
// token and forwards the rest untouched.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	token, err := c.token()
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return c.http.Do(req)
}

// DoStream replays a request whose response body keeps arriving. It differs
// from Do only in having no overall deadline; the request's context ends it.
func (c *Client) DoStream(req *http.Request) (*http.Response, error) {
	token, err := c.token()
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return c.stream.Do(req)
}

// DialUpgrade opens an interactive session — exec or attach — against the API
// server, negotiating one of the Kubernetes channel subprotocols. It returns
// the socket and the subprotocol that was agreed.
func (c *Client) DialUpgrade(
	ctx context.Context,
	path string,
	header map[string][]string,
	subprotocols []string,
) (*websocket.Conn, string, error) {
	endpoint, err := c.wsURL(path)
	if err != nil {
		return nil, "", err
	}

	token, err := c.token()
	if err != nil {
		return nil, "", err
	}

	out := http.Header{}
	for name, values := range header {
		// The dialer sets these itself; duplicating them makes the handshake
		// invalid rather than merely redundant.
		if isHandshakeHeader(name) {
			continue
		}
		for _, value := range values {
			out.Add(name, value)
		}
	}
	out.Set("Authorization", "Bearer "+token)

	dialer := *c.dialer
	dialer.Subprotocols = subprotocols

	conn, resp, err := dialer.DialContext(ctx, endpoint, out)
	if err != nil {
		if resp != nil {
			return nil, "", readRefusedError(resp)
		}
		return nil, "", fmt.Errorf("open session: %w", err)
	}
	return conn, conn.Subprotocol(), nil
}

// RefusedError is returned by DialUpgrade when the API server replied with a
// non-101 status. It carries the HTTP status code and the message from the
// Kubernetes Status body so the bastion can relay the right code to the client.
type RefusedError struct {
	StatusCode int
	Message    string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("api server refused the session: %d %s", e.StatusCode, e.Message)
}

// readRefusedError reads the response body, extracts the Kubernetes Status
// message if present, and returns a RefusedError with the HTTP status code.
func readRefusedError(resp *http.Response) *RefusedError {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	var status struct {
		Message string `json:"message"`
	}
	msg := resp.Status
	if json.Unmarshal(body, &status) == nil && status.Message != "" {
		msg = status.Message
	}
	return &RefusedError{StatusCode: resp.StatusCode, Message: msg}
}

// handshakeHeaders are owned by the WebSocket dialer.
var handshakeHeaders = []string{
	"Upgrade", "Connection", "Sec-Websocket-Key", "Sec-Websocket-Version",
	"Sec-Websocket-Protocol", "Sec-Websocket-Extensions", "Authorization",
}

func isHandshakeHeader(name string) bool {
	for _, header := range handshakeHeaders {
		if strings.EqualFold(header, name) {
			return true
		}
	}
	return false
}

// wsURL turns an API path into the ws(s) endpoint for an upgraded session.
func (c *Client) wsURL(path string) (string, error) {
	parsed, err := url.Parse(c.URL(path))
	if err != nil {
		return "", fmt.Errorf("build session URL: %w", err)
	}
	if parsed.Scheme == "https" {
		parsed.Scheme = "wss"
	} else {
		parsed.Scheme = "ws"
	}
	return parsed.String(), nil
}

// token returns the service account token, re-reading the file only when its
// mtime changes. Projected service account tokens are rotated by replacing the
// file in place roughly every hour; a stat is far cheaper than a full read on
// every proxied request.
func (c *Client) token() (string, error) {
	info, err := os.Stat(c.tokenPath)
	if err != nil {
		return "", fmt.Errorf("stat service account token: %w", err)
	}
	mtime := info.ModTime()

	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.tokenValue != "" && c.tokenMtime.Equal(mtime) {
		return c.tokenValue, nil
	}

	raw, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return "", fmt.Errorf("read service account token: %w", err)
	}
	c.tokenValue = strings.TrimSpace(string(raw))
	c.tokenMtime = mtime
	return c.tokenValue, nil
}

// URL builds an absolute API server URL from a proxied path.
func (c *Client) URL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return c.baseURL + path
}

// ResponseLimit is the agent's own cap: the most a response sent in parts may
// be, before the server's ceiling lowers it for a connection.
func (c *Client) ResponseLimit() int { return c.maxBody }

// ReadBody reads a response body under the size cap. It holds the whole body, so
// it is the path for a server that does not take parts, and its cap is always
// the default one.
func ReadBody(body io.ReadCloser) ([]byte, error) {
	defer body.Close()

	limited := io.LimitReader(body, MaxResponseBody+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(out) > MaxResponseBody {
		return nil, ErrResponseTooLarge
	}
	return out, nil
}

// versionInfo is the subset of /version the agent reports in its handshake.
type versionInfo struct {
	GitVersion string `json:"gitVersion"`
}

// ServerVersion asks the API server what it is running, so KubeMG can display
// the cluster's version without opening a connection of its own.
func (c *Client) ServerVersion() (string, error) {
	req, err := http.NewRequest(http.MethodGet, c.URL("/version"), nil)
	if err != nil {
		return "", err
	}

	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("api server returned %s for /version", resp.Status)
	}

	var info versionInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		return "", fmt.Errorf("decode /version: %w", err)
	}
	return info.GitVersion, nil
}
