package platform

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Evidence endpoints accept scalar parameters, including comma-separated
// capture_ids. Only omission can select the default time or a live read.
func evidenceQuery(w http.ResponseWriter, r *http.Request, bounds map[string]*time.Time) (url.Values, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid evidence query"})
		return nil, false
	}
	for key, values := range q {
		if len(values) != 1 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "repeated evidence parameter"})
			return nil, false
		}
		if dst := bounds[key]; dst != nil {
			t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(values[0]))
			if err != nil || t.IsZero() {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid " + key})
				return nil, false
			}
			*dst = t.UTC()
		}
	}
	return q, true
}
