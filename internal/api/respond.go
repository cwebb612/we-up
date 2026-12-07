package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"time"
)

// Every response body is either {"data": ...} or {"error": "..."}
// (PLAN.md section 5). DELETE and logout answer 204 with no body.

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

const maxBodyBytes = 64 << 10

// readJSON decodes the request body into dst. On failure it writes a 400
// and returns false.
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

// Query parameter limits for list endpoints.
const (
	defaultLimit = 100
	maxLimit     = 1000
)

// listQuery holds the common ?since=, ?until=, and ?limit= parameters.
type listQuery struct {
	since, until time.Time // zero when not given
	limit        int
}

// readListQuery parses the list parameters. On failure it writes a 400 and
// returns false.
func readListQuery(w http.ResponseWriter, r *http.Request) (listQuery, bool) {
	q := listQuery{limit: defaultLimit}
	var errs []error
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &q.since}, {"until", &q.until}} {
		if v := r.URL.Query().Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %q is not an RFC 3339 time such as 2026-12-07T16:00:00Z", p.name, v))
			}
			*p.dst = t
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxLimit {
			errs = append(errs, fmt.Errorf("limit: %q is not a number from 1 to %d", v, maxLimit))
		}
		q.limit = n
	}
	if err := errors.Join(errs...); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return listQuery{}, false
	}
	return q, true
}
