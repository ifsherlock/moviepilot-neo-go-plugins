package net

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Each upstream has a separate admission gate, shared only by this engine.
type APIClient struct{ client *http.Client }

func NewAPIClient(base http.RoundTripper, source MetadataSource) *APIClient {
	limit := 2
	if source == MetadataSourceTMDB {
		limit = 4
	}
	return &APIClient{client: &http.Client{
		Transport:     &metadataTransport{base: base, source: source, gate: newMetadataGate(limit)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       30 * time.Second,
	}}
}

func (c *APIClient) DoRequest(ctx context.Context, method, baseURL, endpoint string, body any, params url.Values, headers map[string]string) ([]byte, error) {
	target := baseURL + endpoint
	if len(params) > 0 {
		target += "?" + params.Encode()
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return nil, fmt.Errorf("invalid metadata request")
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		// url.Error includes the query string, which may contain the user's key.
		if e, ok := err.(*url.Error); ok {
			err = e.Err
		}
		return nil, fmt.Errorf("%s request: %w", req.URL.Hostname(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("metadata response exceeds %d bytes", limit)
	}
	return data, nil
}
func UnmarshalResponse[T any](data []byte) (T, error) {
	var value T
	err := json.Unmarshal(data, &value)
	return value, err
}
