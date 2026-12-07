package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"strconv"
	"strings"
)

// Grant kinds.
const (
	GrantLink     = "link"
	GrantPassword = "password"
)

// GrantCookieName is the viewer grant cookie name for a page. dev drops the
// `__Host-` prefix (PA_DEV).
func GrantCookieName(pageID string, dev bool) string {
	if dev {
		return "pa_g_" + pageID
	}
	return "__Host-pa_g_" + pageID
}

// PageKey is the per-page-instance identity used as the pageID for link
// secrets and grants: slug plus db id and created_at, so a page re-created
// under a reused slug never accepts old secrets or grants.
func PageKey(slug string, id, createdAt int64) string {
	return slug + "~" + strconv.FormatInt(id, 10) + "~" + strconv.FormatInt(createdAt, 10)
}

func mac(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

// LinkSecret is the secret-link token for a page:
// base32(HMAC(key, "link|"+pageID+"|"+epoch))[:26], lower-case, no padding.
func LinkSecret(key []byte, pageID string, shareEpoch int64) string {
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(
		mac(key, "link|"+pageID+"|"+strconv.FormatInt(shareEpoch, 10)))
	return strings.ToLower(s[:26])
}

// CheckLinkSecret compares a presented secret in constant time.
func CheckLinkSecret(key []byte, pageID string, shareEpoch int64, presented string) bool {
	return hmac.Equal([]byte(LinkSecret(key, pageID, shareEpoch)), []byte(presented))
}

// SignGrant returns the grant cookie value for pageID: kind is GrantLink or
// GrantPassword, exp is unix seconds. Page ids never contain '|' or '.'.
func SignGrant(key []byte, pageID, kind string, shareEpoch, exp int64) string {
	payload := pageID + "|" + kind + "|" + strconv.FormatInt(shareEpoch, 10) + "|" + strconv.FormatInt(exp, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac(key, "grant|"+payload))
}

// VerifyGrant checks signature, page id, share_epoch and expiry (nowUnix) and
// returns the grant kind. The caller still checks the kind against the
// page's current share mode.
func VerifyGrant(key []byte, value, pageID string, shareEpoch, nowUnix int64) (kind string, ok bool) {
	p, s, found := strings.Cut(value, ".")
	if !found {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return "", false
	}
	sig, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || !hmac.Equal(sig, mac(key, "grant|"+string(raw))) {
		return "", false
	}
	f := strings.Split(string(raw), "|")
	if len(f) != 4 || f[0] != pageID {
		return "", false
	}
	epoch, err1 := strconv.ParseInt(f[2], 10, 64)
	exp, err2 := strconv.ParseInt(f[3], 10, 64)
	if err1 != nil || err2 != nil || epoch != shareEpoch || exp <= nowUnix {
		return "", false
	}
	if f[1] != GrantLink && f[1] != GrantPassword {
		return "", false
	}
	return f[1], true
}
