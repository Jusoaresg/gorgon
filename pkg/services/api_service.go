package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/internal/logging"
)

var (
	telegramBotTokenPattern = regexp.MustCompile(`/bot[^/\s"?]+`)
	sensitiveQueryPattern   = regexp.MustCompile(`(?i)([?&](?:apikey|api_key|token)=)[^&\s"]+`)
)

// redactURL masks sensitive credentials (Telegram bot tokens and API key/token query parameters)
// in URLs and error strings before logging or returning errors.
func redactURL(rawURL string) string {
	redacted := telegramBotTokenPattern.ReplaceAllString(rawURL, "/botREDACTED")
	redacted = sensitiveQueryPattern.ReplaceAllString(redacted, "${1}REDACTED")
	return redacted
}

func sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return &url.Error{
			Op:  urlErr.Op,
			URL: redactURL(urlErr.URL),
			Err: urlErr.Err,
		}
	}
	return err
}

// APIService provides a robust, reusable HTTP client for interacting with internal and external APIs.
type APIService struct {
	Url            string
	Client         *http.Client
	Logger         *slog.Logger
	DefaultHeaders map[string]string
}

// APIError represents an HTTP error with response status code and body details.
type APIError struct {
	StatusCode int
	Method     string
	URL        string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API request %s %s failed with status %d: %s", e.Method, redactURL(e.URL), e.StatusCode, e.Body)
}

// Option configures an APIService instance.
type Option func(*APIService)

// WithTimeout configures the HTTP client timeout.
func WithTimeout(timeout time.Duration) Option {
	return func(a *APIService) {
		if a.Client != nil {
			a.Client.Timeout = timeout
		}
	}
}

// WithHTTPClient overrides the underlying http.Client.
func WithHTTPClient(client *http.Client) Option {
	return func(a *APIService) {
		if client != nil {
			a.Client = client
		}
	}
}

// WithDefaultHeaders sets default headers to be sent with every request.
func WithDefaultHeaders(headers map[string]string) Option {
	return func(a *APIService) {
		for k, v := range headers {
			a.DefaultHeaders[k] = v
		}
	}
}

// NewAPIService creates a new APIService with normalized base URL and structured logging.
func NewAPIService(url string, logger *slog.Logger, opts ...Option) *APIService {
	url = strings.TrimSpace(url)
	if url != "" && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "http://" + url
	}

	if logger == nil {
		logger = slog.Default()
	}

	svc := &APIService{
		Url: url,
		Client: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return fmt.Errorf("stopped after 10 redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return fmt.Errorf("unsupported redirect scheme: %s", req.URL.Scheme)
				}
				return nil
			},
		},
		Logger:         logger.WithGroup("apiService"),
		DefaultHeaders: make(map[string]string),
	}

	for _, opt := range opts {
		opt(svc)
	}

	return svc
}

func (a *APIService) buildURL(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	base := strings.TrimRight(strings.TrimSpace(a.Url), "/")
	if endpoint == "" {
		return base
	}

	// Prevent protocol-relative URL host hijacking (e.g. "//attacker.com/evil")
	if strings.HasPrefix(endpoint, "//") {
		endpoint = "/" + strings.TrimLeft(endpoint, "/")
	}

	var rawURL string
	if !strings.HasPrefix(endpoint, "/") && !strings.HasPrefix(endpoint, "?") {
		rawURL = base + "/" + endpoint
	} else {
		rawURL = base + endpoint
	}

	baseURL, err := url.Parse(base)
	if err != nil {
		return rawURL
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	// Enforce that scheme and host strictly match the base URL to prevent request forgery
	if parsedURL.Host != baseURL.Host || parsedURL.Scheme != baseURL.Scheme {
		parsedURL.Scheme = baseURL.Scheme
		parsedURL.Host = baseURL.Host
	}

	return parsedURL.String()
}

func decodeResponseBody(body []byte, target any) error {
	if target == nil {
		return nil
	}
	if len(body) == 0 {
		return nil
	}
	switch v := target.(type) {
	case *string:
		*v = string(body)
		return nil
	case *[]byte:
		*v = append([]byte(nil), body...)
		return nil
	default:
		if err := json.Unmarshal(body, target); err != nil {
			return fmt.Errorf("error while decoding response body: %w. Raw body: %s", err, logging.TruncatePreview(string(body), 512))
		}
		return nil
	}
}

func (a *APIService) doRequest(ctx context.Context, method, endpoint string, reqBody io.Reader, reqBytes []byte, headers map[string]string) (*http.Response, []byte, error) {
	fullURL := a.buildURL(endpoint)
	safeURL := redactURL(fullURL)

	if ctx == nil {
		ctx = context.Background()
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, reqBody)
	if err != nil {
		err = sanitizeError(err)
		a.Logger.Error("Failed to create request",
			slog.String("method", method),
			slog.String("url", safeURL),
			slog.String("error", redactURL(err.Error())),
		)
		return nil, nil, fmt.Errorf("error creating %s request: %w", method, err)
	}

	for k, v := range a.DefaultHeaders {
		req.Header.Set(k, v)
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// SSRF protection guard: verify request host matches configured base host
	if baseParsed, err := url.Parse(a.Url); err == nil && baseParsed.Host != "" {
		if req.URL.Host != baseParsed.Host {
			a.Logger.Error("SSRF attempt detected: request host does not match base URL",
				slog.String("request_host", req.URL.Host),
				slog.String("base_host", baseParsed.Host),
			)
			return nil, nil, fmt.Errorf("request host %q does not match configured base host %q", req.URL.Host, baseParsed.Host)
		}
	}

	start := time.Now()
	resp, err := a.Client.Do(req)
	if err != nil {
		err = sanitizeError(err)
		a.Logger.Error(method+" request failed",
			slog.String("url", safeURL),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("error", redactURL(err.Error())),
		)
		return nil, nil, fmt.Errorf("error while making %s request: %w", method, err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		a.Logger.Error("Error reading response body",
			slog.String("url", safeURL),
			slog.Int("status", resp.StatusCode),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("error", err.Error()),
		)
		return resp, nil, fmt.Errorf("error reading response body: %w", err)
	}

	durationMs := time.Since(start).Milliseconds()

	if a.Logger.Enabled(ctx, slog.LevelDebug) {
		logAttrs := []any{
			slog.String("url", safeURL),
			slog.Int("status", resp.StatusCode),
			slog.Int64("duration_ms", durationMs),
			slog.Int("response_bytes", len(bodyBytes)),
		}
		if len(reqBytes) > 0 {
			logAttrs = append(logAttrs, slog.Int("request_bytes", len(reqBytes)))
		}
		// Only attach truncated body previews on HTTP errors or when TRACE is enabled.
		if resp.StatusCode >= http.StatusBadRequest || a.Logger.Enabled(ctx, logging.LevelTrace) {
			if len(reqBytes) > 0 {
				logAttrs = append(logAttrs, slog.String("request_preview", logging.TruncatePreview(string(reqBytes), logging.MaxBodyPreviewBytes)))
			}
			if len(bodyBytes) > 0 {
				logAttrs = append(logAttrs, slog.String("response_preview", logging.TruncatePreview(string(bodyBytes), logging.MaxBodyPreviewBytes)))
			}
		}
		a.Logger.Debug(method+" response", logAttrs...)
	}

	return resp, bodyBytes, nil
}

// Get performs a GET request with background context and unmarshals the response.
func (a *APIService) Get(endpoint string, response any) error {
	return a.GetContext(context.Background(), endpoint, response)
}

// GetContext performs a context-aware GET request and unmarshals the response.
func (a *APIService) GetContext(ctx context.Context, endpoint string, response any, headersInfo ...map[string]string) error {
	var headers map[string]string
	if len(headersInfo) > 0 && headersInfo[0] != nil {
		headers = headersInfo[0]
	}

	resp, bodyBytes, err := a.doRequest(ctx, http.MethodGet, endpoint, nil, nil, headers)
	if err != nil {
		return err
	}

	safeURL := redactURL(a.buildURL(endpoint))

	if resp.StatusCode >= http.StatusBadRequest {
		return &APIError{
			StatusCode: resp.StatusCode,
			Method:     http.MethodGet,
			URL:        safeURL,
			Body:       string(bodyBytes),
		}
	}

	if err := decodeResponseBody(bodyBytes, response); err != nil {
		a.Logger.Error("Error decoding GET response body",
			slog.String("url", safeURL),
			slog.Int("status", resp.StatusCode),
			slog.String("error", err.Error()),
		)
		return err
	}

	a.Logger.Debug("GET request successful",
		slog.String("url", safeURL),
		slog.Int("status", resp.StatusCode),
	)

	return nil
}

// GetWithHeaders performs a GET request with explicit headers.
func (a *APIService) GetWithHeaders(endpoint string, response any, headers map[string]string) error {
	return a.GetContext(context.Background(), endpoint, response, headers)
}

// GetWithHeadersRaw performs a GET request and returns the raw response. The caller owns the response body.
func (a *APIService) GetWithHeadersRaw(endpoint string, headers map[string]string) (*http.Response, error) {
	return a.GetWithHeadersRawContext(context.Background(), endpoint, headers)
}

// GetWithHeadersRawContext performs a raw GET using the supplied context.
func (a *APIService) GetWithHeadersRawContext(ctx context.Context, endpoint string, headers map[string]string) (*http.Response, error) {
	url := a.buildURL(endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("error while creating GET request: %w", sanitizeError(err))
	}

	for k, v := range a.DefaultHeaders {
		req.Header.Set(k, v)
	}

	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error while making GET request: %w", sanitizeError(err))
	}

	return resp, nil
}

// PostRaw performs a POST request and returns the raw response without
// consuming or closing its body. The caller owns the response body.
func (a *APIService) PostRaw(endpoint, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return a.PostRawContext(context.Background(), endpoint, contentType, body, headers)
}

// PostRawContext performs a raw POST using the supplied context.
func (a *APIService) PostRawContext(ctx context.Context, endpoint, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	url := a.buildURL(endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
	if err != nil {
		return nil, fmt.Errorf("error while creating POST request: %w", sanitizeError(err))
	}

	for k, v := range a.DefaultHeaders {
		req.Header.Set(k, v)
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := a.Client.Do(req)
	if err != nil {
		err = sanitizeError(err)
		a.Logger.Error("POST request failed",
			slog.String("url", redactURL(url)),
			slog.String("error", redactURL(err.Error())),
		)
		return nil, fmt.Errorf("error while making POST request: %w", err)
	}

	return resp, nil
}

// Post performs a POST request with background context and unmarshals the response if status is 2xx.
func (a *APIService) Post(endpoint string, requestData any, response any, headersInfo ...map[string]string) (*http.Response, error) {
	return a.PostContext(context.Background(), endpoint, requestData, response, headersInfo...)
}

// PostContext performs a context-aware POST request and unmarshals the response if status is 2xx.
func (a *APIService) PostContext(ctx context.Context, endpoint string, requestData any, response any, headersInfo ...map[string]string) (*http.Response, error) {
	var reqBody io.Reader
	var reqBytes []byte
	isJSON := false

	if requestData != nil {
		switch v := requestData.(type) {
		case string:
			reqBody = strings.NewReader(v)
			reqBytes = []byte(v)
		case []byte:
			reqBody = bytes.NewReader(v)
			reqBytes = v
		case io.Reader:
			reqBody = v
		default:
			jsonData, err := json.Marshal(requestData)
			if err != nil {
				a.Logger.Error("Error marshaling POST request data",
					slog.String("url", redactURL(a.buildURL(endpoint))),
					slog.String("error", err.Error()),
				)
				return nil, fmt.Errorf("error while marshaling request data: %w", err)
			}
			reqBody = bytes.NewReader(jsonData)
			reqBytes = jsonData
			isJSON = true
		}
	}

	headers := make(map[string]string)
	if isJSON {
		headers["Content-Type"] = "application/json"
	}

	if len(headersInfo) > 0 {
		for _, h := range headersInfo {
			for key, value := range h {
				headers[key] = value
			}
		}
	}

	resp, bodyBytes, err := a.doRequest(ctx, http.MethodPost, endpoint, reqBody, reqBytes, headers)
	if err != nil {
		return resp, err
	}

	safeURL := redactURL(a.buildURL(endpoint))

	if response != nil && resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		if err := decodeResponseBody(bodyBytes, response); err != nil {
			a.Logger.Error("Error decoding POST response body",
				slog.String("url", safeURL),
				slog.Int("status", resp.StatusCode),
				slog.String("error", err.Error()),
			)
			return resp, err
		}
	}

	a.Logger.Info("POST request successful",
		slog.String("url", safeURL),
		slog.Int("status", resp.StatusCode),
	)

	return resp, nil
}
