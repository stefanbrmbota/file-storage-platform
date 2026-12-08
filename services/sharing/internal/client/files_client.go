package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// maxResourceResponse ogranicava odgovor Files servisa (jedan resurs).
const maxResourceResponse = 8 << 10

var (
	// ErrResourceNotFound znaci da Files nema folder ni datoteku sa tim ID-jem
	// (404), ili ID nije ispravnog oblika (400).
	ErrResourceNotFound = errors.New("client: resurs nije pronadjen")
	// ErrFilesUnavailable znaci da Files nije odgovorio na vreme ili je vratio
	// neocekivan odgovor; deljenje se tada odbija (503).
	ErrFilesUnavailable = errors.New("client: files servis nije dostupan")
)

// FilesClient poziva internu rutu Files servisa (design 5.4, S8):
//
//	GET /internal/resources/{id}  -> {"id", "type", "ownerId", "name", "parentId"?} | 404
//
// Svaki poziv salje interni token i ima svoj timeout.
type FilesClient struct {
	baseURL string
	token   string
	http    *http.Client
	timeout time.Duration
}

// NewFilesClient pravi klijent; timeout vazi za svaki poziv posebno.
func NewFilesClient(baseURL, internalToken string, timeout time.Duration) *FilesClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &FilesClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   internalToken,
		http:    &http.Client{Timeout: timeout},
		timeout: timeout,
	}
}

// WithHTTPClient menja HTTP klijent (US-68): za pozive preko TLS-a sa CA iz
// konfiguracije (tlsutil.NewClient). Klijent mora imati svoj timeout.
func (c *FilesClient) WithHTTPClient(h *http.Client) *FilesClient {
	c.http = h
	return c
}

// Resource vraca vlasnika, ime i tip foldera ili datoteke.
func (c *FilesClient) Resource(ctx context.Context, id string) (model.Resource, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/internal/resources/"+url.PathEscape(id), nil)
	if err != nil {
		return model.Resource{}, fmt.Errorf("%w: %v", ErrFilesUnavailable, err)
	}
	req.Header.Set(InternalTokenHeader, c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return model.Resource{}, fmt.Errorf("%w: %v", ErrFilesUnavailable, unwrapURLError(err))
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest:
		return model.Resource{}, ErrResourceNotFound
	default:
		return model.Resource{}, fmt.Errorf("%w: status %d", ErrFilesUnavailable, resp.StatusCode)
	}

	var r model.Resource
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResourceResponse)).Decode(&r); err != nil {
		return model.Resource{}, fmt.Errorf("%w: neispravan odgovor", ErrFilesUnavailable)
	}
	// Odgovor mora biti bas trazeni resurs, sa poznatim tipom i vlasnikom.
	if r.ID != id || r.OwnerID == "" || (r.Type != model.ResourceFolder && r.Type != model.ResourceFile) {
		return model.Resource{}, fmt.Errorf("%w: neispravan odgovor", ErrFilesUnavailable)
	}
	return r, nil
}
