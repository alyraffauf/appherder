package appherder

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
)

// staticURLSource tracks a fixed URL that always serves the latest AppImage.
// Without a version or checksum, freshness uses Last-Modified, then Content-Length.
type staticURLSource struct {
	url string
}

func (staticURLSource) Kind() string { return "static" }

func (s staticURLSource) Latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()

	resp, err := s.probe(ctx)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()

	rel := Release{URL: s.url, Version: "latest"}
	if lastModified := resp.Header.Get("Last-Modified"); lastModified != "" {
		rel.Version = lastModified
		if modTime, err := http.ParseTime(lastModified); err == nil {
			rel.ModTime = modTime
		}
	}
	if size, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil {
		rel.Size = size
	}
	return rel, nil
}

// probeURL reads headers with HEAD, falling back to GET for servers that reject
// HEAD with 405 or 501. The caller closes the response body.
func probeURL(ctx context.Context, rawURL string) (*http.Response, error) {
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("probe %s: %w", rawURL, err)
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		resp.Body.Close()
		if method == http.MethodHead && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
			continue
		}
		return nil, fmt.Errorf("probe %s: %s", rawURL, resp.Status)
	}
	return nil, fmt.Errorf("probe %s: no usable response", rawURL)
}

func (s staticURLSource) probe(ctx context.Context) (*http.Response, error) {
	return probeURL(ctx, s.url)
}
