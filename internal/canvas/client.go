package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const userAgent = "canvas-scraper/1.0"

type APIError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Canvas API returned %d for %s: %s", e.StatusCode, e.URL, e.Body)
}

func IsUnavailable(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden || apiErr.StatusCode == http.StatusNotFound)
}

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

func NewClient(baseURL, token string, timeout time.Duration) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse Canvas URL: %w", err)
	}
	if base.Scheme != "https" && base.Scheme != "http" {
		return nil, fmt.Errorf("Canvas URL must use http or https")
	}
	if base.Host == "" {
		return nil, fmt.Errorf("Canvas URL must include a host")
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("Canvas token is empty")
	}
	return &Client{
		base:  base,
		token: strings.TrimSpace(token),
		http:  &http.Client{Timeout: timeout},
	}, nil
}

func (c *Client) BaseURL() string { return c.base.String() }

func (c *Client) Courses(ctx context.Context) ([]Course, error) {
	return getAll[Course](ctx, c, "/api/v1/courses?per_page=100")
}

func (c *Client) Course(ctx context.Context, id int64) (Course, error) {
	var course Course
	err := c.getJSON(ctx, fmt.Sprintf("/api/v1/courses/%d", id), &course)
	return course, err
}

func (c *Client) Modules(ctx context.Context, courseID int64) ([]Module, error) {
	return getAll[Module](ctx, c, fmt.Sprintf("/api/v1/courses/%d/modules?per_page=100", courseID))
}

func (c *Client) ModuleItems(ctx context.Context, courseID, moduleID int64) ([]ModuleItem, error) {
	return getAll[ModuleItem](ctx, c, fmt.Sprintf("/api/v1/courses/%d/modules/%d/items?per_page=100", courseID, moduleID))
}

func (c *Client) File(ctx context.Context, id int64) (File, error) {
	var file File
	err := c.getJSON(ctx, fmt.Sprintf("/api/v1/files/%d", id), &file)
	return file, err
}

func (c *Client) CourseFiles(ctx context.Context, courseID int64) ([]File, error) {
	return getAll[File](ctx, c, fmt.Sprintf("/api/v1/courses/%d/files?per_page=100", courseID))
}

func (c *Client) Page(ctx context.Context, courseID int64, pageURL string) (Page, error) {
	var page Page
	err := c.getJSON(ctx, fmt.Sprintf("/api/v1/courses/%d/pages/%s", courseID, url.PathEscape(pageURL)), &page)
	return page, err
}

func (c *Client) Assignment(ctx context.Context, courseID, assignmentID int64) (Assignment, error) {
	var assignment Assignment
	err := c.getJSON(ctx, fmt.Sprintf("/api/v1/courses/%d/assignments/%d", courseID, assignmentID), &assignment)
	return assignment, err
}

func (c *Client) Download(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func getAll[T any](ctx context.Context, c *Client, endpoint string) ([]T, error) {
	var all []T
	next := endpoint
	for next != "" {
		resp, err := c.do(ctx, next)
		if err != nil {
			return nil, err
		}
		var page []T
		decodeErr := json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("decode Canvas response from %s: %w", next, decodeErr)
		}
		all = append(all, page...)
		next = nextLink(resp.Header.Get("Link"))
	}
	return all, nil
}

func (c *Client) getJSON(ctx context.Context, endpoint string, dst any) error {
	resp, err := c.do(ctx, endpoint)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return fmt.Errorf("decode Canvas response from %s: %w", endpoint, err)
	}
	return nil
}

func (c *Client) do(ctx context.Context, endpoint string) (*http.Response, error) {
	target, err := c.resolve(endpoint)
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("create Canvas request: %w", err)
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/json")
		if strings.EqualFold(target.Host, c.base.Host) {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("request %s: %w", target.Redacted(), err)
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		if retryable(resp.StatusCode) && attempt < 3 {
			delay := retryDelay(resp.Header.Get("Retry-After"), attempt)
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, &APIError{StatusCode: resp.StatusCode, URL: target.Redacted(), Body: strings.TrimSpace(string(body))}
	}
	return nil, fmt.Errorf("request %s exhausted retries", target.Redacted())
}

func (c *Client) resolve(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse endpoint: %w", err)
	}
	if u.IsAbs() {
		return u, nil
	}
	return c.base.ResolveReference(u), nil
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func retryDelay(value string, attempt int) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if delay := time.Until(when); delay > 0 {
			return delay
		}
	}
	return time.Duration(1<<attempt) * time.Second
}

func nextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		sections := strings.Split(part, ";")
		if len(sections) < 2 {
			continue
		}
		isNext := false
		for _, section := range sections[1:] {
			if strings.TrimSpace(section) == `rel="next"` {
				isNext = true
				break
			}
		}
		if isNext {
			return strings.Trim(strings.TrimSpace(sections[0]), "<>")
		}
	}
	return ""
}
