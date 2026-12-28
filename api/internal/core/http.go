package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// HTTPError reaches the client as {"detail": Detail} with Status.
type HTTPError struct {
	Status int
	Detail string
}

func (e *HTTPError) Error() string { return e.Detail }

func Err(status int, format string, args ...any) error {
	return &HTTPError{status, fmt.Sprintf(format, args...)}
}

func JSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func WriteError(w http.ResponseWriter, status int, detail string) {
	JSON(w, status, map[string]string{"detail": detail})
}

// Handle mounts a handler. A returned HTTPError is shown to the client; any other error is logged as a 500.
func (a *App) Handle(pattern string, h func(http.ResponseWriter, *http.Request) error) {
	a.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil || r.Context().Err() != nil {
			return
		}
		var he *HTTPError
		if errors.As(err, &he) {
			WriteError(w, he.Status, he.Detail)
			return
		}
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		WriteError(w, 500, "internal error")
	})
}

// Body reads a request body of at most 1 MiB.
func Body(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return nil, Err(413, "request body is larger than 1 MiB")
	}
	return b, nil
}

// Decode reads a JSON body into v. Unknown fields are ignored, wrong types are a 422.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := Body(w, r)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			kind := map[reflect.Kind]string{reflect.String: "text", reflect.Bool: "true or false", reflect.Int: "a whole number",
				reflect.Float64: "a number", reflect.Slice: "a list", reflect.Map: "an object"}[te.Type.Kind()]
			if kind != "" {
				return Err(422, "%s must be %s", te.Field, kind)
			}
		}
		return Err(422, "invalid JSON body")
	}
	return nil
}

func PathID(r *http.Request) (int, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		return 0, Err(422, "id must be an integer")
	}
	return int(id), nil
}

// QueryInt returns fallback when the parameter is absent, and a 422 outside min..max.
func QueryInt(r *http.Request, name string, fallback, min, max int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || n > max {
		return 0, Err(422, "%s must be an integer from %d to %d", name, min, max)
	}
	return n, nil
}

// QueryBool returns nil when the parameter is absent.
func QueryBool(r *http.Request, name string) (*bool, error) {
	yes, no := true, false
	switch strings.ToLower(r.URL.Query().Get(name)) {
	case "":
		return nil, nil
	case "true", "1", "yes", "on", "t", "y":
		return &yes, nil
	case "false", "0", "no", "off", "f", "n":
		return &no, nil
	}
	return nil, Err(422, "%s must be true or false", name)
}

// QueryTime returns nil when the parameter is absent. A time without a zone is UTC.
func QueryTime(r *http.Request, name string) (*time.Time, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return nil, nil
	}
	t, err := ParseTime(s)
	if err != nil {
		return nil, Err(422, "%s must be an ISO 8601 time", name)
	}
	return &t, nil
}

func ParseTime(s string) (time.Time, error) {
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("not an ISO 8601 time: %q", s)
}

// ISO formats t in UTC with a +00:00 offset and microseconds only when there are any.
func ISO(t time.Time) string {
	t = t.UTC().Truncate(time.Microsecond)
	if t.Nanosecond() == 0 {
		return t.Format("2006-01-02T15:04:05+00:00")
	}
	return t.Format("2006-01-02T15:04:05.000000+00:00")
}
