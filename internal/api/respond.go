package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// Every response body is either {"data": ...} or {"error": "..."}
// (API.md, "Conventions"). DELETE and logout answer 204 with no body.

// writeData writes {"data": v}.
func writeData(w http.ResponseWriter, status int, v any) {
	writeJSON(w, status, map[string]any{"data": v})
}

// writeError writes {"error": msg}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may be gone; nothing to do
}

// serverError logs err and answers 500 without details.
func (s *server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

// dbError answers a failed database call: 404 "<what> <id> not found" for
// db.ErrNotFound, otherwise 500.
func (s *server) dbError(w http.ResponseWriter, r *http.Request, err error, what string, id int64) {
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("%s %d not found", what, id))
		return
	}
	s.serverError(w, r, err)
}

const maxBodyBytes = 64 << 10

// readJSON decodes the request body into dst. On failure it writes a 400
// (or 415) and returns false.
//
// It requires Content-Type: application/json. A plain HTML form on another
// site cannot send that type, which (with SameSite=Strict cookies) protects
// the session against cross-site request forgery.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "request body must be JSON (Content-Type: application/json)")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields() // a typo in a field name is an error, not ignored
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "invalid JSON: more than one value in the body")
		return false
	}
	return true
}

// pathID reads the {id} path value. On failure it writes a 400 and
// returns false.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid id %q", r.PathValue("id")))
		return 0, false
	}
	return id, true
}

// listQuery holds the common ?since=, ?until=, and ?limit= parameters.
type listQuery struct {
	since, until time.Time // zero when not given
	limit        int
}

const maxLimit = 1000

// readListQuery parses the list parameters. On failure it writes a 400 and
// returns false.
func readListQuery(w http.ResponseWriter, r *http.Request) (listQuery, bool) {
	since, errSince := queryTime(r, "since")
	until, errUntil := queryTime(r, "until")
	q := listQuery{since: since, until: until, limit: 100}

	var errLimit error
	if v := r.URL.Query().Get("limit"); v != "" {
		var err error
		if q.limit, err = strconv.Atoi(v); err != nil || q.limit < 1 || q.limit > maxLimit {
			errLimit = fmt.Errorf("limit: %q is not a number from 1 to %d", v, maxLimit)
		}
	}

	if err := errors.Join(errSince, errUntil, errLimit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return listQuery{}, false
	}
	return q, true
}

// queryTime parses an optional RFC 3339 query parameter.
func queryTime(r *http.Request, name string) (time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %q is not an RFC 3339 time such as 2026-12-07T16:00:00Z", name, v)
	}
	return t, nil
}

// mapSlice converts every element of in. It never returns nil, so an empty
// list is [] in JSON, not null.
func mapSlice[T, U any](in []T, convert func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, convert(v))
	}
	return out
}
