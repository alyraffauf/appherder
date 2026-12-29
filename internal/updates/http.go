package updates

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// httpClient is shared by update checks and downloads. It bounds connect, TLS,
// and header time but sets no overall Timeout, so large downloads aren't capped.
var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
	},
}

const (
	// apiTimeout bounds a single small API request end to end.
	apiTimeout = 30 * time.Second
	// downloadIdleTimeout aborts a stalled download without capping total time.
	downloadIdleTimeout = 60 * time.Second
)

type httpStatusError struct {
	code        int
	description string
	status      string
}

func (e *httpStatusError) Error() string {
	return e.description + ": " + e.status
}

// idleTimeoutReader cancels stalled downloads without limiting total duration.
type idleTimeoutReader struct {
	reader  io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func newIdleTimeoutReader(reader io.Reader, timeout time.Duration, cancel context.CancelFunc) *idleTimeoutReader {
	timer := time.AfterFunc(timeout, cancel)
	timer.Stop()
	return &idleTimeoutReader{reader: reader, timer: timer, timeout: timeout}
}

func (t *idleTimeoutReader) Read(buf []byte) (int, error) {
	t.timer.Reset(t.timeout)
	bytesRead, err := t.reader.Read(buf)
	t.timer.Stop()
	return bytesRead, err
}

// httpGetOK returns a 200 response, closing the body before returning errors.
// customize may add request headers. The caller closes resp.Body on success.
func httpGetOK(ctx context.Context, url, desc string, customize func(*http.Request)) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if customize != nil {
		customize(req)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", desc, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &httpStatusError{code: resp.StatusCode, description: desc, status: resp.Status}
	}
	return resp, nil
}

// DownloadToTemp downloads url to a temporary file and returns its path. The
// caller must remove the file.
func DownloadToTemp(ctx context.Context, url, prefix string, progress Progress, name string) (string, error) {
	tmp, err := os.CreateTemp("", prefix+"-*.appimage")
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	if err := download(ctx, url, tmp, progress, name); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("close download: %w", err)
	}
	return tmpName, nil
}

func download(ctx context.Context, url string, writer io.Writer, progress Progress, name string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	resp, err := httpGetOK(ctx, url, fmt.Sprintf("download %s", url), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body := io.Reader(newIdleTimeoutReader(resp.Body, downloadIdleTimeout, cancel))
	body = newProgressReader(body, progress, name, resp.ContentLength)
	_, err = io.Copy(writer, body)
	return err
}

// Progress receives download progress updates. total is -1 when the server
// reports no content length.
type Progress interface {
	Download(name string, received, total int64)
}

type progressReader struct {
	reader   io.Reader
	progress Progress
	name     string
	total    int64
	received int64
}

func newProgressReader(reader io.Reader, progress Progress, name string, total int64) io.Reader {
	if progress == nil {
		return reader
	}
	return &progressReader{reader: reader, progress: progress, name: name, total: total}
}

func (pr *progressReader) Read(buf []byte) (int, error) {
	bytesRead, err := pr.reader.Read(buf)
	pr.received += int64(bytesRead)
	pr.progress.Download(pr.name, pr.received, pr.total)
	return bytesRead, err
}
