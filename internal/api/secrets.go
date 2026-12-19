package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/secrets"
)

// secretBody is the request body of create and update. The value is only ever
// read here, encrypted and dropped: it is not logged and not echoed.
type secretBody struct {
	Name           string  `json:"name"`
	Value          *string `json:"value"`
	UpstreamBase   string  `json:"upstream_base"`
	InjectKind     string  `json:"inject_kind"`
	InjectName     string  `json:"inject_name"`
	InjectTemplate string  `json:"inject_template"`
	RatePerMin     int     `json:"rate_per_min"`
}

func (b secretBody) input() secrets.Input {
	return secrets.Input{Name: b.Name, Value: b.Value, UpstreamBase: b.UpstreamBase, InjectKind: b.InjectKind,
		InjectName: b.InjectName, InjectTemplate: b.InjectTemplate, RatePerMin: b.RatePerMin}
}

func (a *API) secretOut(ctx context.Context, s db.Secret) (secrets.Out, error) {
	pages, err := a.deps.DB.SecretPageSlugs(ctx, s.ID)
	return secrets.ToOut(s, pages), err
}

// listSecrets handles GET /secrets.
func (a *API) listSecrets(w http.ResponseWriter, r *http.Request) {
	all, err := a.deps.DB.ListSecrets(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]secrets.Out, 0, len(all))
	for _, s := range all {
		o, err := a.secretOut(r.Context(), s)
		if err != nil {
			a.internal(w, err)
			return
		}
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": out})
}

// saveSecret validates, encrypts and stores. create = POST (409 if the name exists).
func (a *API) saveSecret(w http.ResponseWriter, r *http.Request, b secretBody, create bool) {
	ctx := r.Context()
	old, getErr := a.deps.DB.GetSecretByName(ctx, b.Name)
	exists := getErr == nil
	if getErr != nil && !errors.Is(getErr, db.ErrNotFound) {
		a.internal(w, getErr)
		return
	}
	if create && exists {
		auth.WriteError(w, http.StatusConflict, "conflict", "a secret with this name exists")
		return
	}
	in, e := secrets.Validate(b.input(), !exists)
	if e != nil {
		invalid(e.Code, e.Msg).write(w)
		return
	}
	row := db.Secret{Name: in.Name, UpstreamBase: in.UpstreamBase, InjectKind: in.InjectKind,
		InjectName: in.InjectName, InjectTemplate: in.InjectTemplate, RatePerMin: in.RatePerMin}
	if in.Value != nil {
		ct, nonce, err := secrets.Encrypt(a.secretKey, in.Name, []byte(*in.Value))
		if err != nil {
			a.internal(w, err)
			return
		}
		row.Ciphertext, row.Nonce = ct, nonce
	}
	var saved db.Secret
	var err error
	status := http.StatusOK
	if exists {
		saved, err = a.deps.DB.UpdateSecret(ctx, row)
	} else {
		status = http.StatusCreated
		saved, err = a.deps.DB.CreateSecret(ctx, row)
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.auditSecret(r, exists, old, saved, in.Value != nil)
	out, err := a.secretOut(ctx, saved)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, status, out)
}

// auditSecret records a create or update: name, upstream and changed settings.
// The value itself is never logged, only that it was set.
func (a *API) auditSecret(r *http.Request, existed bool, old, saved db.Secret, valueSet bool) {
	details := map[string]any{"name": saved.Name, "upstream": saved.UpstreamBase}
	if !existed {
		a.audit(r, "secret.create", db.Page{}, details)
		return
	}
	changed := false
	diff := func(k string, o, n any) {
		if o != n {
			details[k], changed = map[string]any{"old": o, "new": n}, true
		}
	}
	diff("upstream", old.UpstreamBase, saved.UpstreamBase)
	diff("inject_kind", old.InjectKind, saved.InjectKind)
	diff("inject_name", old.InjectName, saved.InjectName)
	diff("inject_template", old.InjectTemplate, saved.InjectTemplate)
	diff("rate_per_min", old.RatePerMin, saved.RatePerMin)
	if valueSet {
		details["value"], changed = "changed", true
	}
	if changed {
		a.audit(r, "secret.update", db.Page{}, details)
	}
}

// createSecret handles POST /secrets.
func (a *API) createSecret(w http.ResponseWriter, r *http.Request) {
	var b secretBody
	if !decodeBody(w, r, &b) {
		return
	}
	a.saveSecret(w, r, b, true)
}

// putSecret handles PUT /secrets/{name}: create or update (the value may be
// left out on update to keep it).
func (a *API) putSecret(w http.ResponseWriter, r *http.Request) {
	var b secretBody
	if !decodeBody(w, r, &b) {
		return
	}
	b.Name = r.PathValue("name")
	a.saveSecret(w, r, b, false)
}

// loadSecret finds the secret named in the path.
func (a *API) loadSecret(w http.ResponseWriter, r *http.Request) (db.Secret, bool) {
	s, err := a.deps.DB.GetSecretByName(r.Context(), r.PathValue("name"))
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such secret")
		return db.Secret{}, false
	}
	if err != nil {
		a.internal(w, err)
		return db.Secret{}, false
	}
	return s, true
}

// deleteSecret handles DELETE /secrets/{name}.
func (a *API) deleteSecret(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSecret(w, r)
	if !ok {
		return
	}
	if err := a.deps.DB.DeleteSecret(r.Context(), s.Name); err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "secret.delete", db.Page{}, map[string]any{"name": s.Name, "upstream": s.UpstreamBase})
	w.WriteHeader(http.StatusNoContent)
}

// attachSecret handles PUT and DELETE /secrets/{name}/pages/{slug}.
func (a *API) attachSecret(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSecret(w, r)
	if !ok {
		return
	}
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	was, err := a.deps.DB.SecretPageSlugs(r.Context(), s.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	action := "secret.attach"
	if r.Method == http.MethodPut {
		err = a.deps.DB.AttachSecret(r.Context(), s.ID, p.ID)
	} else {
		action = "secret.detach"
		err = a.deps.DB.DetachSecret(r.Context(), s.ID, p.ID)
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	pages, err := a.deps.DB.SecretPageSlugs(r.Context(), s.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	if slices.Contains(was, p.Slug) != slices.Contains(pages, p.Slug) {
		a.audit(r, action, p, map[string]any{"secret": s.Name, "upstream": s.UpstreamBase})
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": s.Name, "pages": pages})
}
