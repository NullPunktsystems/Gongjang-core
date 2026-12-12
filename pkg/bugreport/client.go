package bugreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultAPIURL is the default Nullpunkt bug report API endpoint.
	DefaultAPIURL = "https://api-sandbox.nullpunkt.xenoo.dev"

	defaultSubmitTimeout  = 15 * time.Second
	maxSubmitResponseSize = 64 << 10 // 64 KiB
)

// Submit validates and scrubs req client-side via SanitizeRequest, then sends
// a single explicit POST <apiBaseURL>/api/v1/bug-report request. Zero
// background goroutines or retries are spawned.
func Submit(ctx context.Context, httpClient *http.Client, apiBaseURL string, req Request) (*Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clean := SanitizeRequest(req)
	if err := Validate(clean); err != nil {
		return nil, err
	}

	endpoint, err := buildBugReportEndpoint(apiBaseURL)
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(clean)
	if err != nil {
		return nil, fmt.Errorf("bugreport: marshal request: %w", err)
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultSubmitTimeout}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("bugreport: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("bugreport: submit failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubmitResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("bugreport: read response: %w", err)
	}
	if len(body) > maxSubmitResponseSize {
		return nil, errors.New("bugreport: response exceeds 64 KiB limit")
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted {
		var errEnv struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &errEnv)
		detail := strings.TrimSpace(errEnv.Message)
		if detail == "" {
			detail = strings.TrimSpace(errEnv.Error)
		}
		if detail == "" {
			detail = strings.TrimSpace(string(body))
		}
		if detail != "" {
			return nil, fmt.Errorf("bugreport: HTTP %d: %s", resp.StatusCode, detail)
		}
		return nil, fmt.Errorf("bugreport: HTTP %d", resp.StatusCode)
	}

	var out Response
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("bugreport: decode response: %w", err)
	}
	return &out, nil
}

func buildBugReportEndpoint(apiBaseURL string) (string, error) {
	base := strings.TrimSpace(apiBaseURL)
	if base == "" {
		base = DefaultAPIURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("bugreport: invalid apiBaseURL %q", apiBaseURL)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/bug-report"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}
