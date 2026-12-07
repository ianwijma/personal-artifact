package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// compare handles GET /pages/{slug}/compare?a=&b= (spec section 4).
func (a *API) compare(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	var nums [2]int64
	for i, k := range []string{"a", "b"} {
		n, err := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
		if err != nil || n < 1 {
			invalid("invalid_version", "a and b must be version numbers").write(w)
			return
		}
		nums[i] = n
	}
	var vs [2]db.Version
	for i, n := range nums {
		v, err := a.deps.DB.GetVersion(r.Context(), p.ID, n)
		if errors.Is(err, db.ErrNotFound) {
			auth.WriteError(w, http.StatusNotFound, "not_found", "no such version")
			return
		}
		if err != nil {
			a.internal(w, err)
			return
		}
		vs[i] = v
	}
	sum, err := a.diff.Summarize(r.Context(), vs[0], vs[1])
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url": a.compareURL(p.Slug, nums[0], nums[1]), "added_words": sum.AddedWords,
		"removed_words": sum.RemovedWords, "files": sum.Files,
	})
}

func (a *API) compareURL(slug string, x, y int64) string {
	return strings.TrimRight(a.deps.Config.PublicURL, "/") + "/page/" + slug + "@" +
		strconv.FormatInt(x, 10) + "~" + strconv.FormatInt(y, 10) + "/"
}
