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

func writeData(writer http.ResponseWriter, status int, value any) {
	writeJSON(writer, status, map[string]any{"data": value})
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writeJSON(writer, status, map[string]string{"error": message})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func (api *server) serverError(writer http.ResponseWriter, request *http.Request, err error) {
	api.log.Error("request failed", "method", request.Method, "path", request.URL.Path, "err", err)
	writeError(writer, http.StatusInternalServerError, "internal server error")
}

func (api *server) dbError(writer http.ResponseWriter, request *http.Request, err error, what string, id int64) {
	if errors.Is(err, db.ErrNotFound) {
		writeError(writer, http.StatusNotFound, fmt.Sprintf("%s %d not found", what, id))
		return
	}
	api.serverError(writer, request, err)
}

const maxBodyBytes = 64 << 10

// readJSON requires Content-Type: application/json. A form on another site
// cannot send that type, which (with SameSite=Strict cookies) stops
// cross-site request forgery.
func readJSON(writer http.ResponseWriter, request *http.Request, destination any) bool {
	if mediaType, _, _ := mime.ParseMediaType(request.Header.Get("Content-Type")); mediaType != "application/json" {
		writeError(writer, http.StatusUnsupportedMediaType, "request body must be JSON (Content-Type: application/json)")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeError(writer, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	if decoder.More() {
		writeError(writer, http.StatusBadRequest, "invalid JSON: more than one value in the body")
		return false
	}
	return true
}

func pathID(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(writer, http.StatusBadRequest, fmt.Sprintf("invalid id %q", request.PathValue("id")))
		return 0, false
	}
	return id, true
}

type listQuery struct {
	since, until time.Time
	limit        int
}

const maxLimit = 1000

func readListQuery(writer http.ResponseWriter, request *http.Request) (listQuery, bool) {
	since, errSince := queryTime(request, "since")
	until, errUntil := queryTime(request, "until")
	query := listQuery{since: since, until: until, limit: 100}

	var errLimit error
	if value := request.URL.Query().Get("limit"); value != "" {
		var err error
		if query.limit, err = strconv.Atoi(value); err != nil || query.limit < 1 || query.limit > maxLimit {
			errLimit = fmt.Errorf("limit: %q is not a number from 1 to %d", value, maxLimit)
		}
	}

	if err := errors.Join(errSince, errUntil, errLimit); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return listQuery{}, false
	}
	return query, true
}

func queryTime(request *http.Request, name string) (time.Time, error) {
	value := request.URL.Query().Get(name)
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %q is not an RFC 3339 time such as 2026-12-07T16:00:00Z", name, value)
	}
	return parsed, nil
}

func mapSlice[T, U any](in []T, convert func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, value := range in {
		out = append(out, convert(value))
	}
	return out
}
