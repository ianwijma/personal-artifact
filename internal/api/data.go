package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/datastore"
	"github.com/ianwijma/personal-artifact/internal/db"
)

func (a *API) dataLimits() datastore.Limits {
	return datastore.Limits{MaxValueBytes: a.deps.Config.DataMaxValKB * 1024, MaxPageBytes: a.deps.Config.DataMaxKBPage * 1024}
}

// listData handles GET /pages/{slug}/data?prefix=.
func (a *API) listData(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	items, err := a.deps.DB.ListData(r.Context(), p.ID, r.URL.Query().Get("prefix"))
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": datastore.ToItems(items)})
}

// getData handles GET /pages/{slug}/data/{key}.
func (a *API) getData(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	it, err := a.deps.DB.GetData(r.Context(), p.ID, r.PathValue("key"))
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such key")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, datastore.ToItem(it))
}

// putData handles PUT /pages/{slug}/data/{key}: the body is the JSON value.
func (a *API) putData(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	l := a.dataLimits()
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(l.MaxValueBytes)+1))
	if err != nil {
		invalid("invalid_body", "cannot read body").write(w)
		return
	}
	it, e, err := datastore.Put(r.Context(), a.deps.DB, p.ID, r.PathValue("key"), raw, nil, l)
	if e != nil {
		(&apiErr{e.Status, e.Code, e.Msg}).write(w)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "data.put", p, map[string]any{"key": it.Key}) // never the value
	writeJSON(w, http.StatusOK, datastore.ToItem(it))
}

// deleteData handles DELETE /pages/{slug}/data/{key}.
func (a *API) deleteData(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	err := a.deps.DB.DeleteData(r.Context(), p.ID, r.PathValue("key"), nil)
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such key")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "data.delete", p, map[string]any{"key": r.PathValue("key")})
	w.WriteHeader(http.StatusNoContent)
}

// clearData handles DELETE /pages/{slug}/data: removes every key.
func (a *API) clearData(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	n, err := a.deps.DB.ClearData(r.Context(), p.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n > 0 {
		a.audit(r, "data.clear", p, map[string]any{"keys": n})
	}
	w.WriteHeader(http.StatusNoContent)
}
