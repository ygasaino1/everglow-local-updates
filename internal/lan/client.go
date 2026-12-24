package lan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ygasaino1/everglow-local-updates/internal/core"
)

// Idle is how long a transfer may stall before it is abandoned and retried.
var Idle = 30 * time.Second

// Client reads from a Server. It implements core.Remote.
type Client struct {
	Host string // name or address, optionally with :port
	Code string
}

func (c *Client) get(ctx context.Context, path, file, rng string) (*http.Response, error) {
	host := c.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, fmt.Sprint(Port))
	}
	u := url.URL{Scheme: "http", Host: host, Path: path}
	if file != "" {
		u.RawQuery = url.Values{"path": {file}}.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(codeHeader, c.Code)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	// No proxy: this is always a LAN address.
	res, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		res.Body.Close()
		return nil, errors.New(strings.TrimSpace(string(b)))
	}
	return res, nil
}

var transport = &http.Transport{
	DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	MaxIdleConnsPerHost: 2,
	IdleConnTimeout:     30 * time.Second,
}

func (c *Client) State(ctx context.Context) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, Idle)
	defer cancel()
	res, err := c.get(ctx, "/v1/state", "", "")
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	var s state
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return nil, nil, err
	}
	return s.Hashes, s.Installed, nil
}

// Status fails on servers older than v0.4.2.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.get(ctx, "/v1/status", "", "")
	if err != nil {
		return s, err
	}
	defer res.Body.Close()
	return s, json.NewDecoder(res.Body).Decode(&s)
}

// Busy implements core.Reporter.
func (c *Client) Busy(ctx context.Context) string {
	s, err := c.Status(ctx)
	if err != nil {
		return ""
	}
	return s.Text()
}

// Chunks may take minutes while the server indexes a large file.
func (c *Client) Chunks(ctx context.Context, path string) ([]core.Chunk, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	res, err := c.get(ctx, "/v1/chunks", path, "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var list []core.Chunk
	return list, json.NewDecoder(res.Body).Decode(&list)
}

type stallGuard struct {
	io.ReadCloser
	timer  *time.Timer
	cancel context.CancelFunc
}

func (g stallGuard) Read(p []byte) (int, error) {
	g.timer.Reset(Idle)
	n, err := g.ReadCloser.Read(p)
	g.timer.Stop() // time spent writing to disk does not count
	return n, err
}

func (g stallGuard) Close() error {
	g.timer.Stop()
	err := g.ReadCloser.Close()
	g.cancel()
	return err
}

func (c *Client) Open(ctx context.Context, path string, from, n int64) (io.ReadCloser, error) {
	if n <= 0 {
		return io.NopCloser(strings.NewReader("")), nil
	}
	ctx, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(Idle, cancel)
	res, err := c.get(ctx, "/v1/file", path, fmt.Sprintf("bytes=%d-%d", from, from+n-1))
	timer.Stop()
	if err == nil && res.StatusCode != http.StatusPartialContent {
		res.Body.Close()
		err = errors.New("server ignored the byte range")
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return stallGuard{res.Body, timer, cancel}, nil
}

// Found is a server that answered a broadcast.
type Found struct{ Name, Addr string }

// Discover broadcasts on every IPv4 network and collects answers.
func Discover(wait time.Duration) []Found {
	c, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return nil
	}
	defer c.Close()
	targets := []net.IP{net.IPv4bcast}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() && n.IP.To4() != nil && len(n.Mask) == 4 {
			ip := make(net.IP, 4)
			for i := range ip {
				ip[i] = n.IP.To4()[i] | ^n.Mask[i]
			}
			targets = append(targets, ip)
		}
	}
	for _, ip := range targets {
		c.WriteTo([]byte(hello), &net.UDPAddr{IP: ip, Port: Port})
	}
	c.SetReadDeadline(time.Now().Add(wait))
	var out []Found
	seen := map[string]bool{}
	buf := make([]byte, 300)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return out
		}
		name, ok := strings.CutPrefix(string(buf[:n]), reply)
		host, _, _ := net.SplitHostPort(from.String())
		if ok && !seen[host] {
			seen[host] = true
			out = append(out, Found{name, host})
		}
	}
}
