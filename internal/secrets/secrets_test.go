package secrets

import (
	"bytes"
	"testing"
)

func TestEncryptRoundTrip(t *testing.T) {
	key := DeriveKey(bytes.Repeat([]byte("k"), 32))
	if len(key) != 32 || bytes.Equal(key, bytes.Repeat([]byte("k"), 32)) {
		t.Fatalf("derived key %x", key)
	}
	if !bytes.Equal(key, DeriveKey(bytes.Repeat([]byte("k"), 32))) {
		t.Error("derivation is not deterministic")
	}
	ct, nonce, err := Encrypt(key, "gh", []byte("sk-live-123"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("sk-live-123")) {
		t.Error("ciphertext holds the plaintext")
	}
	if got, err := Decrypt(key, "gh", ct, nonce); err != nil || string(got) != "sk-live-123" {
		t.Errorf("decrypt: %q %v", got, err)
	}
	ct2, nonce2, _ := Encrypt(key, "gh", []byte("sk-live-123"))
	if bytes.Equal(nonce, nonce2) || bytes.Equal(ct, ct2) {
		t.Error("nonce reused")
	}
	// A changed PA_SECRET_KEY makes it unreadable; so does another secret name.
	if _, err := Decrypt(DeriveKey(bytes.Repeat([]byte("z"), 32)), "gh", ct, nonce); err == nil {
		t.Error("decrypted with another key")
	}
	if _, err := Decrypt(key, "other", ct, nonce); err == nil {
		t.Error("decrypted under another name")
	}
	ct[0] ^= 1
	if _, err := Decrypt(key, "gh", ct, nonce); err == nil {
		t.Error("decrypted tampered data")
	}
}

func TestValidate(t *testing.T) {
	v := "x"
	ok := Input{Name: "gh", Value: &v, UpstreamBase: "https://api.example.com/v1", InjectKind: "header", InjectName: "Authorization", InjectTemplate: "Bearer {{value}}"}
	if in, e := Validate(ok, true); e != nil || in.RatePerMin != 60 {
		t.Fatalf("valid: %v %+v", e, in)
	}
	cases := map[string]func(i *Input){
		"name":          func(i *Input) { i.Name = "a/b" },
		"http":          func(i *Input) { i.UpstreamBase = "http://api.example.com" },
		"creds":         func(i *Input) { i.UpstreamBase = "https://u:p@api.example.com" },
		"query in base": func(i *Input) { i.UpstreamBase = "https://api.example.com/?a=1" },
		"kind":          func(i *Input) { i.InjectKind = "cookie" },
		"host header":   func(i *Input) { i.InjectName = "Host" },
		"no placeholder": func(i *Input) {
			i.InjectTemplate = "Bearer abc"
		},
		"newline in value": func(i *Input) { s := "a\nb"; i.Value = &s },
		"rate":             func(i *Input) { i.RatePerMin = 99999 },
	}
	for name, mut := range cases {
		in := ok
		mut(&in)
		if _, e := Validate(in, true); e == nil {
			t.Errorf("%s accepted", name)
		}
	}
	noVal := ok
	noVal.Value = nil
	if _, e := Validate(noVal, true); e == nil {
		t.Error("create without value accepted")
	}
	if _, e := Validate(noVal, false); e != nil {
		t.Errorf("update without value: %v", e)
	}
	q := ok
	q.InjectKind, q.InjectName, q.InjectTemplate = "query", "api_key", ""
	if in, e := Validate(q, true); e != nil || in.InjectTemplate != Placeholder {
		t.Errorf("query: %v %+v", e, in)
	}
}
