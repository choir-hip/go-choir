package provider

import (
	"context"
	"net/http"
)

type attemptKey struct{}

// WithInferenceAttempts observes each explicit inference Do, including key
// rotation and auth retries. Never expose requests, headers or error bodies.
// Providers call begin and its status callback synchronously in dispatch order.
func WithInferenceAttempts(ctx context.Context, begin func(string) func(int)) context.Context {
	return context.WithValue(ctx, attemptKey{}, begin)
}

func doInference(client *http.Client, r *http.Request, model string) (*http.Response, error) {
	begin, _ := r.Context().Value(attemptKey{}).(func(string) func(int))
	if begin == nil {
		return client.Do(r)
	}
	done := begin(model)
	resp, err := client.Do(r)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	done(status)
	return resp, err
}
