package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const DefaultBaseURL = "https://api.tripsy.app"

type Client struct {
	BaseURL           string
	Token             string
	AuthScheme        string
	HTTPClient        *http.Client
	discardErrorBody  bool
	emailMetadataOnly bool
	// RequireJSON rejects nonempty successful replies that are not a single JSON value.
	RequireJSON bool
}

type Response struct {
	StatusCode int
	Data       any
}

var (
	ErrSubscriptionUpdate = errors.New("subscription status cannot be changed through CLI or MCP")
	ErrResponseSizeLimit  = errors.New("response size limit exceeded, request fewer fields or a shorter range")
	ErrPageLimit          = errors.New("page limit exceeded, narrow the requested range")
)

type Error struct {
	StatusCode int
	Data       any
	Raw        []byte
}

func (e *Error) Error() string {
	body := strings.TrimSpace(string(e.Raw[:min(2048, len(e.Raw))]))
	if body == "" {
		return fmt.Sprintf("Tripsy API returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("Tripsy API returned HTTP %d: %s", e.StatusCode, body)
}

// The Go default keeps only two idle HTTP/1.1 connections per host. Keep
// enough for parallel MCP reads without changing the process-wide defaults,
// the overall idle limit, the idle timeout or HTTP/2 negotiation.
var sharedTransport = sync.OnceValue(func() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil // Continue using the custom default RoundTripper.
	}
	transport := base.Clone()
	transport.MaxIdleConnsPerHost = 16
	return transport
})

func NewClient(baseURL, token string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTPClient: &http.Client{
			Transport:     sharedTransport(),
			Timeout:       60 * time.Second,
			CheckRedirect: checkRedirect,
		},
	}
}

// WithoutErrorBody shares the HTTP transport but discards error details on
// requests from the returned client, leaving the original client unchanged.
func (c *Client) WithoutErrorBody() *Client {
	if c == nil {
		return nil
	}
	client := *c
	client.discardErrorBody = true
	return &client
}

func (c *Client) Request(ctx context.Context, method, path string, query url.Values, body any) (*Response, error) {
	remaining := int64(maxResponseBytes)
	return c.request(ctx, method, path, query, body, &remaining)
}

const (
	maxResponseBytes = 160 << 20 // Allow a large base64-encoded attachment in one read.
	maxListBytes     = 64 << 20
	maxListPages     = 1000
)

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("too many API redirects")
	}
	if len(via) > 0 {
		origin := via[0].URL
		if req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) || req.URL.User != nil {
			return fmt.Errorf("unexpected API redirect destination")
		}
	}
	return nil
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, body any, remaining *int64) (*Response, error) {
	target, err := c.url(path, query)
	if err != nil {
		return nil, err
	}
	if err := validateTransportationQuery(target); err != nil {
		return nil, err
	}

	var reader io.Reader
	if body != nil {
		var encoded []byte
		switch v := body.(type) {
		case []byte:
			encoded = v
		case string:
			encoded = []byte(v)
		default:
			encoded, err = json.Marshal(v)
			if err != nil {
				return nil, err
			}
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(encoded, &fields) == nil {
			for _, field := range []string{"is_premium", "premium_expiration_date"} {
				if _, present := fields[field]; present {
					return nil, ErrSubscriptionUpdate
				}
			}
			if err := validateTransportationFields(method, target, fields); err != nil {
				return nil, err
			}
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(method), target, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(c.Token) != "" {
		scheme := strings.TrimSpace(c.AuthScheme)
		if scheme == "" {
			scheme = "Token"
		}
		req.Header.Set("Authorization", scheme+" "+strings.TrimSpace(c.Token))
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	limit := *remaining
	if resp.StatusCode >= 400 {
		limit = min(limit, 1<<20)
		if c.discardErrorBody {
			// Read to the same limit so truncated responses still fail and
			// complete responses leave the connection available for reuse.
			n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, limit+1))
			if err != nil {
				return nil, err
			}
			if n > limit {
				return nil, &Error{StatusCode: resp.StatusCode}
			}
			*remaining -= n
			return &Response{StatusCode: resp.StatusCode}, &Error{StatusCode: resp.StatusCode}
		}
	}
	// Skip plain GET bodies that cannot fit. A compressed length is not
	// a decoded byte count, and a small or missing length proves nothing.
	oversized := resp.ContentLength > limit && req.Method == http.MethodGet &&
		resp.StatusCode == http.StatusOK && !resp.Uncompressed && resp.Header.Get("Content-Encoding") == ""
	var raw []byte
	if !oversized {
		if c.emailMetadataOnly && resp.StatusCode < 400 {
			return readBookingEmailPage(resp, remaining)
		}
		raw, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
	}

	if oversized || int64(len(raw)) > limit {
		if resp.StatusCode >= 400 {
			return nil, &Error{StatusCode: resp.StatusCode}
		}
		return nil, ErrResponseSizeLimit
	}
	*remaining -= int64(len(raw))
	if c.RequireJSON && resp.StatusCode < 400 {
		data, err := parseJSONResponse(raw)
		if err != nil {
			return nil, err
		}
		return &Response{StatusCode: resp.StatusCode, Data: data}, nil
	}
	parsed := parseBody(resp.Header.Get("Content-Type"), raw)
	result := &Response{
		StatusCode: resp.StatusCode,
		Data:       parsed,
	}
	if resp.StatusCode >= 400 {
		return result, &Error{StatusCode: resp.StatusCode, Data: parsed, Raw: raw}
	}
	return result, nil
}

var ErrIncompleteList = errors.New("Incomplete list. Retry the request.")

func (c *Client) RequestAllPages(ctx context.Context, method, path string, query url.Values, body any) (*Response, error) {
	if !strings.EqualFold(method, http.MethodGet) {
		return c.Request(ctx, method, path, query, body)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	remaining := int64(maxListBytes)
	resp, err := c.request(ctx, method, path, query, body, &remaining)
	if err != nil {
		return resp, err
	}

	root, ok := resp.Data.(map[string]any)
	if !ok {
		return resp, nil
	}
	next, err := paginationNext(root)
	if err != nil {
		return nil, err
	}
	if next == "" {
		return resp, nil
	}
	items, ok := root["results"].([]any)
	if !ok {
		return nil, ErrIncompleteList
	}

	visited := map[string]bool{}
	for next != "" {
		if len(visited) >= maxListPages-1 {
			return nil, ErrPageLimit
		}
		if visited[next] {
			return nil, fmt.Errorf("pagination loop detected at %s", next)
		}
		visited[next] = true

		target, err := c.url(next, nil)
		if err != nil {
			return nil, err
		}
		pageURL, err := url.Parse(target)
		if err != nil {
			return nil, err
		}
		baseURL, err := url.Parse(c.BaseURL)
		if err != nil {
			return nil, err
		}
		if pageURL.Scheme != baseURL.Scheme || !strings.EqualFold(pageURL.Host, baseURL.Host) || pageURL.User != nil {
			return nil, fmt.Errorf("pagination URL must use the configured Tripsy API origin")
		}

		pageResp, err := c.request(ctx, method, next, nil, nil, &remaining)
		if err != nil {
			return pageResp, err
		}
		pageRoot, ok := pageResp.Data.(map[string]any)
		if !ok {
			return nil, ErrIncompleteList
		}
		pageItems, ok := pageRoot["results"].([]any)
		if !ok {
			return nil, ErrIncompleteList
		}
		next, err = paginationNext(pageRoot)
		if err != nil {
			return nil, err
		}
		items = append(items, pageItems...)
	}

	root["results"] = items
	root["next"] = nil
	root["previous"] = nil
	resp.Data = root
	return resp, nil
}

func (c *Client) UploadFile(ctx context.Context, uploadURL, bucket string, headers map[string]string, filePath string) error {
	// #nosec G304 -- filePath is the explicit user-selected file for the upload command.
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 100<<20 {
		return fmt.Errorf("document must be a regular file between 1 byte and 100 MiB")
	}
	return c.uploadDocument(ctx, uploadURL, bucket, headers, file, info.Size())
}

// UploadDocumentBytes sends explicit content only to an API-issued S3 document URL.
// It never uses the Tripsy Authorization header or follows upload redirects.
func (c *Client) UploadDocumentBytes(ctx context.Context, uploadURL, bucket string, headers map[string]string, content []byte) error {
	return c.uploadDocument(ctx, uploadURL, bucket, headers, bytes.NewReader(content), int64(len(content)))
}

func (c *Client) uploadDocument(ctx context.Context, uploadURL, bucket string, headers map[string]string, body io.Reader, size int64) error {
	u, err := url.Parse(uploadURL)
	if err != nil {
		return fmt.Errorf("invalid document upload URL")
	}
	host := strings.ToLower(u.Hostname())
	prefix := strings.ToLower(bucket) + ".s3"
	if bucket == "" || u.Scheme != "https" || u.User != nil || u.Port() != "" || !strings.HasSuffix(host, ".amazonaws.com") || !(host == prefix+".amazonaws.com" || strings.HasPrefix(host, prefix+".") || strings.HasPrefix(host, prefix+"-")) {
		return fmt.Errorf("document upload URL must address the private bucket on HTTPS S3")
	}
	if u.Query().Get("X-Amz-Signature") == "" {
		return fmt.Errorf("document upload URL must be presigned")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), body)
	if err != nil {
		return err
	}
	request.ContentLength = size
	for key, value := range headers {
		switch strings.ToLower(key) {
		case "content-type":
			request.Header.Set(key, value)
		case "content-length":
			if value != fmt.Sprint(size) {
				return fmt.Errorf("upload size does not match the signed content length")
			}
		default:
			return fmt.Errorf("unsupported private document upload header %s", key)
		}
	}
	uploadClient := *c.httpClient()
	uploadClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("document upload redirects are not allowed")
	}
	response, err := uploadClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("private document upload failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("document upload returned HTTP %d; document was not attached", response.StatusCode)
	}
	return nil
}

// Only an absent, null or empty link ends the list. A malformed link
// must not turn the pages collected so far into a successful response.
func paginationNext(root map[string]any) (string, error) {
	value := root["next"]
	if value == nil {
		return "", nil
	}
	next, ok := value.(string)
	if !ok {
		return "", ErrIncompleteList
	}
	return strings.TrimSpace(next), nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) url(path string, query url.Values) (string, error) {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		u, err := url.Parse(path)
		if err != nil {
			return "", err
		}
		addQuery(u, query)
		return u.String(), nil
	}

	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + "/" + strings.TrimLeft(path, "/"))
	if err != nil {
		return "", err
	}
	addQuery(u, query)
	return u.String(), nil
}

func addQuery(u *url.URL, query url.Values) {
	if len(query) == 0 {
		return
	}
	values := u.Query()
	for key, items := range query {
		for _, item := range items {
			values.Add(key, item)
		}
	}
	u.RawQuery = values.Encode()
}

// An upstream service may return an HTML error page with HTTP 200. MCP
// accepts an empty response or one complete JSON value regardless of headers.
func parseJSONResponse(raw []byte) (any, error) {
	if len(bytes.Trim(raw, " \r\n\t")) == 0 {
		return nil, nil
	}
	var data any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil || len(bytes.Trim(raw[decoder.InputOffset():], " \r\n\t")) > 0 {
		return nil, errors.New("invalid API response")
	}
	return data, nil
}

func parseBody(contentType string, raw []byte) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}

	if strings.Contains(contentType, "application/json") || bytes.HasPrefix(trimmed, []byte("{")) || bytes.HasPrefix(trimmed, []byte("[")) {
		var data any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&data); err == nil {
			return data
		}
	}
	return string(raw)
}
