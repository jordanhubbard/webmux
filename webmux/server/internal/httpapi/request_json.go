package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// requestJSONError retains which decode failed because some endpoints use
// different responses for an invalid first value and invalid trailing data.
// Unwrap preserves errors such as http.MaxBytesError for endpoint error mapping.
type requestJSONError struct {
	err      error
	trailing bool
}

func (e *requestJSONError) Error() string { return e.err.Error() }
func (e *requestJSONError) Unwrap() error { return e.err }

// readRequestJSON reads exactly one bounded JSON value. It only parses: callers
// retain their own size limit, schema policy, domain validation and HTTP errors.
func readRequestJSON(w http.ResponseWriter, r *http.Request, out any, limit int64, rejectUnknown bool) *requestJSONError {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	if rejectUnknown {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(out); err != nil {
		return &requestJSONError{err: err}
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		return &requestJSONError{err: err, trailing: true}
	}
	return nil
}
