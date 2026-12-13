// Package asset names the app's own static files by a hash of their content
// and serves them. A changed file gets a new URL and an unchanged file keeps
// its URL, so a hashed URL can be cached for ever (D40).
package asset

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path"
	"strings"
)

// Name puts a hash of data before the extension of name:
// "style.css" becomes "style-1a2b3c4d5e6f.css".
func Name(name string, data []byte) string {
	sum := sha256.Sum256(data)
	ext := path.Ext(name)
	return strings.TrimSuffix(name, ext) + "-" + hex.EncodeToString(sum[:6]) + ext
}

// Handler serves one file under a hashed name: cached for a year, immutable.
func Handler(contentType string, data []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	})
}

// NotFound answers an unknown file name. The answer is never stored: a CDN
// would otherwise keep the 404 of a name that the next release does serve.
func NotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.NotFound(w, r)
}
