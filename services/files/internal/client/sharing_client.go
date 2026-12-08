package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
)

// ErrSharingUnavailable means the Sharing service did not answer in time,
// is not running or answered with something other than 200. The caller shows
// the data it has without the share list (fallback, US-50).
var ErrSharingUnavailable = errors.New("sharing service unavailable")

// maxSharesBody limits how much of Sharing's answer is read (1 MB).
const maxSharesBody = 1 << 20

// SharingClient reads who a folder or file is shared with (design 5.4, S7):
//
//	GET /internal/resources/{id}/shares?ownerId=...  ->  200 {"shares": [{"granteeId", "permission"}]}
//
// A resource that is not shared is 200 with an empty list. Every other answer
// (404, 5xx, timeout, broken JSON) counts as "Sharing unavailable".
type SharingClient struct {
	baseURL string
	token   string
	http    *http.Client
	timeout time.Duration
}

// NewSharingClient returns a client whose every call has its own timeout
// (US-49). The share list only adds to what the user sees, so the timeout is
// short (FILES_SHARING_TIMEOUT): a slow Sharing must not slow down the folder view.
func NewSharingClient(baseURL, internalToken string, timeout time.Duration) *SharingClient {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &SharingClient{
		baseURL: baseURL,
		token:   internalToken,
		http:    &http.Client{Timeout: timeout},
		timeout: timeout,
	}
}

// WithHTTPClient replaces the HTTP client (tlsutil.NewClient, TLS between services).
func (c *SharingClient) WithHTTPClient(h *http.Client) *SharingClient {
	c.http = h
	return c
}

// Shares returns the users the resource is shared with.
func (c *SharingClient) Shares(ctx context.Context, ownerID, resourceID string) ([]model.Share, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/internal/resources/%s/shares?ownerId=%s",
		c.baseURL, url.PathEscape(resourceID), url.QueryEscape(ownerID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set(InternalTokenHeader, c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSharingUnavailable, unwrapURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrSharingUnavailable, resp.StatusCode)
	}

	var body struct {
		Shares []model.Share `json:"shares"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSharesBody)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: invalid response", ErrSharingUnavailable)
	}
	if body.Shares == nil {
		body.Shares = []model.Share{}
	}
	return body.Shares, nil
}

// unwrapURL drops the full request address from the error (it would end up
// in the log); only the cause stays.
func unwrapURL(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}
