// Package proxy is the secret-hiding proxy (spec section 21): a page asks
// /_pa/proxy/<id>/<name>/<rest>, the server adds the stored secret and calls
// the upstream. Only the owner's own page visits may use it (D24).
//
// Logs carry the upstream host and status only: never the value, the path or
// the query, and never a Go error text (url.Error prints the full URL, which
// holds the secret for query injection).
package proxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
	"github.com/ianwijma/personal-artifact/internal/secrets"
)

// Options configure a Handler.
type Options struct {
	DB           *db.DB
	Key          []byte // secrets.DeriveKey(PA_SECRET_KEY)
	Verify       func(r *http.Request) (runtime.Claims, db.Page, bool)
	Timeout      time.Duration
	MaxBytes     int64
	AllowPrivate bool
	Logger       *slog.Logger
	Now          func() time.Time
}

// Handler serves /_pa/proxy/{id}/{name}[/{rest...}].
type Handler struct {
	o         Options
	pinned    *http.Transport
	resolve   func(ctx context.Context, host string) ([]net.IP, error)
	transport http.RoundTripper // tests only: replaces the pinned transport

	mu    sync.Mutex
	rates map[int64]*window
}

type window struct {
	start time.Time
	n     int
}

type pinKey struct{}

// New builds the handler.
func New(o Options) *Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	h := &Handler{o: o, rates: map[int64]*window{}}
	h.resolve = func(ctx context.Context, host string) ([]net.IP, error) {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		out := make([]net.IP, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, a.IP)
		}
		return out, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	h.pinned = &http.Transport{
		Proxy: nil, // never an environment proxy
		// Dial the address that was checked, whatever name the request carries:
		// a second DNS lookup could answer differently (DNS rebinding).
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			ip, _ := ctx.Value(pinKey{}).(net.IP)
			if ip == nil {
				return nil, errors.New("proxy: no pinned address")
			}
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}
	return h
}

func fail(w http.ResponseWriter, status int, code, msg string) { auth.WriteError(w, status, code, msg) }

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
var nat64 = &net.IPNet{IP: net.ParseIP("64:ff9b::"), Mask: net.CIDRMask(96, 128)}
var ipv4Compat = &net.IPNet{IP: net.ParseIP("::"), Mask: net.CIDRMask(96, 128)}
var zeroNet = &net.IPNet{IP: net.IPv4(0, 0, 0, 0), Mask: net.CIDRMask(8, 32)}

// Blocked reports whether ip is private, loopback, link-local (cloud metadata
// 169.254.169.254 included), unspecified, multicast or shared address space.
func Blocked(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil { // also unwraps ::ffff:a.b.c.d
		ip = v4
	} else if len(ip) == net.IPv6len {
		// NAT64 64:ff9b::/96 and IPv4-compatible ::a.b.c.d embed an IPv4 address.
		if nat64.Contains(ip) || ipv4Compat.Contains(ip) {
			return Blocked(net.IP(ip[12:16]))
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		cgnat.Contains(ip) || zeroNet.Contains(ip)
}

// pin resolves host once and returns the address to dial. blocked = an address
// is not allowed (any one of several is enough to refuse: no mixed answers).
func (h *Handler) pin(ctx context.Context, host string) (ip net.IP, blocked bool, err error) {
	var ips []net.IP
	if lit := net.ParseIP(host); lit != nil {
		ips = []net.IP{lit}
	} else if ips, err = h.resolve(ctx, host); err != nil || len(ips) == 0 {
		return nil, false, errors.New("proxy: cannot resolve host")
	}
	if !h.o.AllowPrivate {
		for _, x := range ips {
			if Blocked(x) {
				return nil, true, nil
			}
		}
	}
	return ips[0], false, nil
}

// allow is the per-secret fixed-window rate limit.
func (h *Handler) allow(s db.Secret) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.o.Now()
	w := h.rates[s.ID]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &window{start: now}
		h.rates[s.ID] = w
	}
	if w.n >= s.RatePerMin {
		return false
	}
	w.n++
	return true
}

var (
	requestHeaders  = []string{"Content-Type", "Accept", "Accept-Language", "If-None-Match", "If-Modified-Since"}
	responseHeaders = []string{"Content-Type", "Content-Length", "ETag", "Cache-Control", "Last-Modified"}
)

// target builds the upstream URL: base + cleaned rest + query (+ the secret
// for query injection). It cannot leave base: the path is cleaned against "/"
// and only the path of base is ever joined.
func target(base *url.URL, rest, rawQuery, injectKind, injectName, value string) *url.URL {
	clean := path.Clean("/" + rest)
	if strings.HasSuffix(rest, "/") && clean != "/" {
		clean += "/"
	}
	u := &url.URL{Scheme: base.Scheme, Host: base.Host}
	u.Path = strings.TrimRight(base.Path, "/") + clean
	if clean == "/" && base.Path != "" && !strings.HasSuffix(base.Path, "/") {
		u.Path = base.Path // no rest: the base itself
	}
	u.RawQuery = rawQuery
	if injectKind == "query" {
		q := u.Query()
		q.Set(injectName, value)
		u.RawQuery = q.Encode()
	}
	return u
}

// ServeHTTP handles one proxied call.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	w.Header().Set("Access-Control-Expose-Headers", "ETag, Cache-Control, Last-Modified, Content-Type")
	claims, p, ok := h.o.Verify(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized", "invalid page token")
		return
	}
	if claims.Kind != runtime.KindOwner { // D24
		fail(w, http.StatusForbidden, "owner_only", "the proxy works only while the owner views the page")
		return
	}
	ctx := r.Context()
	sec, err := h.o.DB.GetSecretByName(ctx, r.PathValue("name"))
	attached := false
	if err == nil {
		attached, err = h.o.DB.SecretAttached(ctx, sec.ID, p.ID)
	}
	if errors.Is(err, db.ErrNotFound) || (err == nil && !attached) {
		fail(w, http.StatusNotFound, "not_found", "no such secret on this page")
		return
	}
	if err != nil {
		h.o.Logger.Error("proxy lookup", "err", err)
		fail(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	if !h.allow(sec) {
		fail(w, http.StatusTooManyRequests, "rate_limited", "too many calls through this secret")
		return
	}
	if r.ContentLength > h.o.MaxBytes {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", "request body is too large")
		return
	}
	value, err := secrets.Decrypt(h.o.Key, sec.Name, sec.Ciphertext, sec.Nonce)
	if err != nil {
		h.o.Logger.Error("proxy: secret cannot be decrypted (PA_SECRET_KEY changed?)", "secret", sec.Name)
		fail(w, http.StatusInternalServerError, "internal", "secret cannot be read; set it again")
		return
	}
	base, err := url.Parse(sec.UpstreamBase)
	if err != nil || base.Host == "" {
		fail(w, http.StatusInternalServerError, "internal", "bad upstream_base")
		return
	}
	host := base.Hostname()
	u := target(base, r.PathValue("rest"), r.URL.RawQuery, sec.InjectKind, sec.InjectName, string(value))

	ip, blocked, err := h.pin(ctx, host)
	if blocked {
		h.o.Logger.Warn("proxy blocked upstream", "host", host)
		fail(w, http.StatusForbidden, "upstream_blocked", "the upstream address is not allowed")
		return
	}
	if err != nil {
		h.o.Logger.Warn("proxy upstream error", "host", host, "kind", "resolve")
		fail(w, http.StatusBadGateway, "upstream_error", "cannot resolve the upstream host")
		return
	}

	ctx, cancel := context.WithTimeout(context.WithValue(ctx, pinKey{}, ip), h.o.Timeout)
	defer cancel()
	var body io.Reader
	if r.ContentLength != 0 && r.Body != nil && r.Body != http.NoBody {
		body = http.MaxBytesReader(w, r.Body, h.o.MaxBytes)
	}
	out, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		fail(w, http.StatusBadGateway, "upstream_error", "bad upstream request")
		return
	}
	if body != nil {
		out.ContentLength = r.ContentLength
	}
	for _, k := range requestHeaders {
		for _, v := range r.Header.Values(k) {
			out.Header.Add(k, v)
		}
	}
	if sec.InjectKind == "header" {
		out.Header.Set(sec.InjectName, strings.ReplaceAll(sec.InjectTemplate, secrets.Placeholder, string(value)))
	}
	out.Header.Set("User-Agent", "personal-artifacts-proxy")

	var rt http.RoundTripper = h.pinned
	if h.transport != nil {
		rt = h.transport
	}
	client := &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // returned to the page as is
	}
	resp, err := client.Do(out)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "request body is too large")
			return
		}
		h.o.Logger.Warn("proxy upstream error", "host", u.Host, "kind", "request")
		fail(w, http.StatusBadGateway, "upstream_error", "the upstream did not answer")
		return
	}
	defer resp.Body.Close()
	h.o.Logger.Info("proxy", "host", u.Host, "status", resp.StatusCode)
	if resp.ContentLength > h.o.MaxBytes {
		fail(w, http.StatusBadGateway, "upstream_error", "the upstream response is too large")
		return
	}
	for _, k := range responseHeaders {
		for _, v := range resp.Header.Values(k) {
			w.Header().Add(k, v)
		}
	}
	w.Header().Del("Set-Cookie")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	n, err := io.Copy(w, io.LimitReader(resp.Body, h.o.MaxBytes+1))
	if n > h.o.MaxBytes || err != nil {
		panic(http.ErrAbortHandler) // too large or broken mid-stream: cut the connection, never send a short body as complete
	}
}
