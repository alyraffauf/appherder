package appherder

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// jsonFeedSource reads the current AppImage from a JSON document. The download
// URL may change every build. versionKey and urlKey are dot-separated field
// paths. When sha256Key is set, freshness is that digest; otherwise the
// artifact's Last-Modified, then Content-Length.
type jsonFeedSource struct {
	url        string
	versionKey string
	urlKey     string
	sha256Key  string
}

func (jsonFeedSource) Kind() string { return "json" }

func (s jsonFeedSource) Latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()

	resp, err := httpGetOK(ctx, s.url, fmt.Sprintf("fetch JSON feed %s", s.url), nil)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()

	root, err := decodeJSONFeed(resp.Body)
	if err != nil {
		return Release{}, fmt.Errorf("decode JSON feed %s: %w", s.url, err)
	}

	versionKey, urlKey := s.fieldKeys()
	version, err := jsonField(root, versionKey)
	if err != nil {
		return Release{}, fmt.Errorf("JSON feed %s: %w", s.url, err)
	}
	if version == "" {
		return Release{}, fmt.Errorf("JSON feed %s: version field %q is empty", s.url, versionKey)
	}

	download, err := jsonField(root, urlKey)
	if err != nil {
		return Release{}, fmt.Errorf("JSON feed %s: %w", s.url, err)
	}
	if download == "" {
		return Release{}, fmt.Errorf("JSON feed %s: download field %q is empty", s.url, urlKey)
	}
	if err := requireHTTPURL(download); err != nil {
		return Release{}, fmt.Errorf("JSON feed %s: download field %q: %w", s.url, urlKey, err)
	}

	rel := Release{Version: version, URL: download}
	if s.sha256Key != "" {
		sum, err := jsonField(root, s.sha256Key)
		if err != nil {
			return Release{}, fmt.Errorf("JSON feed %s: %w", s.url, err)
		}
		sum = strings.TrimPrefix(sum, "sha256:")
		if sum == "" {
			return Release{}, fmt.Errorf("JSON feed %s: sha256 field %q is empty", s.url, s.sha256Key)
		}
		rel.SHA256 = sum
		return rel, nil
	}

	probe, err := probeURL(ctx, download)
	if err != nil {
		return Release{}, err
	}
	defer probe.Body.Close()

	if lastModified := probe.Header.Get("Last-Modified"); lastModified != "" {
		if modTime, err := http.ParseTime(lastModified); err == nil {
			rel.ModTime = modTime
		}
	}
	if size, err := strconv.ParseInt(probe.Header.Get("Content-Length"), 10, 64); err == nil {
		rel.Size = size
	}
	if rel.ModTime.IsZero() && rel.Size <= 0 {
		return Release{}, fmt.Errorf("JSON feed %s: artifact %s has neither Last-Modified nor Content-Length", s.url, download)
	}
	return rel, nil
}

// fieldKeys applies the defaults for omitted or empty paths.
func (s jsonFeedSource) fieldKeys() (versionKey, urlKey string) {
	versionKey = s.versionKey
	if versionKey == "" {
		versionKey = "version"
	}
	urlKey = s.urlKey
	if urlKey == "" {
		urlKey = "downloadUrl"
	}
	return versionKey, urlKey
}

func decodeJSONFeed(r io.Reader) (any, error) {
	dec := json.NewDecoder(io.LimitReader(r, apiResponseLimit))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	return root, nil
}

// jsonField returns the string or number at path, a dot-separated list of
// object keys. Empty segments are an error.
func jsonField(root any, keyPath string) (string, error) {
	segments := strings.Split(keyPath, ".")
	current := root
	for i, seg := range segments {
		if seg == "" {
			return "", fmt.Errorf("empty path segment in %q", keyPath)
		}
		obj, ok := current.(map[string]any)
		if !ok {
			if i == 0 {
				return "", fmt.Errorf("feed is not a JSON object")
			}
			return "", fmt.Errorf("field %q is not an object", strings.Join(segments[:i], "."))
		}
		next, ok := obj[seg]
		if !ok {
			return "", fmt.Errorf("missing field %q", strings.Join(segments[:i+1], "."))
		}
		current = next
	}
	switch value := current.(type) {
	case string:
		return value, nil
	case json.Number:
		return value.String(), nil
	default:
		return "", fmt.Errorf("field %q must be a string or number", keyPath)
	}
}

func requireHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("%q is not an absolute http or https URL", raw)
	}
	return nil
}
