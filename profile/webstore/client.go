package webstore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Client speaks the /profile/v1 HTTP protocol served by cmd/wasmdemo.
type Client struct {
	BaseURL string // e.g. "http://192.168.1.20:8080/profile/v1"
	Token   string // shared secret sent in X-Profile-Token
	HTTP    *http.Client

	defaultOnce sync.Once
	defaultHTTP *http.Client
}

type statusResp struct {
	Initialized bool       `json:"initialized"`
	Meta        *Meta      `json:"meta,omitempty"`
	Lease       *leaseInfo `json:"lease,omitempty"`
	QuotaBytes  int64      `json:"quotaBytes"`
	UsedBytes   int64      `json:"usedBytes"`
}

type leaseInfo struct {
	Held        bool      `json:"held"`
	DeviceLabel string    `json:"deviceLabel,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt,omitempty"`
}

type initReq struct {
	Meta        Meta              `json:"meta"`
	LeaseID     string            `json:"leaseId"`
	DeviceLabel string            `json:"deviceLabel,omitempty"`
	ManifestB64 string            `json:"manifestB64"`
	Blobs       map[string]string `json:"blobs,omitempty"`
}

type leaseReq struct {
	LeaseID     string `json:"leaseId"`
	DeviceLabel string `json:"deviceLabel,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

type leaseResp struct {
	LeaseID    string    `json:"leaseId"`
	ExpiresAt  time.Time `json:"expiresAt"`
	Seq        uint64    `json:"seq"`
	QuotaBytes int64     `json:"quotaBytes"`
	UsedBytes  int64     `json:"usedBytes"`
}

type commitReq struct {
	ExpectedSeq uint64            `json:"expectedSeq"`
	NewSeq      uint64            `json:"newSeq"`
	ManifestB64 string            `json:"manifestB64"`
	Blobs       map[string]string `json:"blobs,omitempty"`
	Uploaded    []string          `json:"uploaded,omitempty"`
	DeleteBlobs []string          `json:"deleteBlobs,omitempty"`
}

type commitResp struct {
	Seq        uint64    `json:"seq"`
	ExpiresAt  time.Time `json:"expiresAt"`
	QuotaBytes int64     `json:"quotaBytes"`
	UsedBytes  int64     `json:"usedBytes"`
}

type gcReq struct {
	ExpectedSeq uint64   `json:"expectedSeq"`
	KeepBlobs   []string `json:"keepBlobs"`
}

type gcResp struct {
	Deleted    int   `json:"deleted"`
	QuotaBytes int64 `json:"quotaBytes"`
	UsedBytes  int64 `json:"usedBytes"`
}

type errResp struct {
	Error       string    `json:"error"`
	Message     string    `json:"message,omitempty"`
	DeviceLabel string    `json:"deviceLabel,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt,omitempty"`
}

func noRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		// Copy shallowly to ensure redirects are never followed even
		// when a caller passes a custom http.Client.
		cp := *c.HTTP
		cp.CheckRedirect = noRedirect
		return &cp
	}
	c.defaultOnce.Do(func() {
		c.defaultHTTP = &http.Client{
			Timeout:       DefaultHTTPTimeout,
			CheckRedirect: noRedirect,
		}
	})
	return c.defaultHTTP
}

func (c *Client) newRequest(ctx context.Context, method, path, leaseID string, body io.Reader, contentType string) (*http.Request, error) {
	u := strings.TrimRight(c.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("X-Profile-Token", c.Token)
	}
	if leaseID != "" {
		req.Header.Set("X-Lease-ID", leaseID)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// On GOOS=js, instruct Go's Fetch RoundTripper to enforce
	// same-origin and refuse HTTP redirects.
	if runtime.GOOS == "js" {
		req.Header.Set("js.fetch:mode", "same-origin")
		req.Header.Set("js.fetch:credentials", "same-origin")
		req.Header.Set("js.fetch:redirect", "error")
	}
	return req, nil
}

func (c *Client) do(req *http.Request, maxResp int64) (int, []byte, error) {
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return resp.StatusCode, nil, ErrUnauthorized
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResp+1))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if int64(len(b)) > maxResp {
		return resp.StatusCode, nil, ErrTooLarge
	}
	return resp.StatusCode, b, nil
}

func decodeStrictJSON(body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func mapHTTPError(code int, body []byte) error {
	var er errResp
	_ = json.Unmarshal(body, &er)
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrUnauthorized
	case http.StatusNotFound:
		return ErrNotInitialized
	case http.StatusRequestEntityTooLarge:
		return ErrTooLarge
	case http.StatusInsufficientStorage:
		return ErrQuotaExceeded
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusConflict:
		switch er.Error {
		case "lease_held":
			return &LeaseHeldError{
				DeviceLabel: SanitizeDeviceLabel(er.DeviceLabel),
				ExpiresAt:   er.ExpiresAt,
			}
		case "lease_lost":
			return ErrLeaseLost
		case "seq_conflict":
			return ErrConflict
		case "already_initialized":
			return ErrAlreadyInitialized
		default:
			return ErrConflict
		}
	default:
		if code >= 500 {
			return fmt.Errorf("%w: HTTP %d", ErrUnreachable, code)
		}
		msg := SanitizeDeviceLabel(er.Message)
		if msg == "" {
			msg = SanitizeDeviceLabel(string(body))
		}
		return fmt.Errorf("webstore: HTTP %d: %s", code, msg)
	}
}

func clampNonNegative(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}

func (c *Client) Status(ctx context.Context) (*statusResp, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/status", "", nil, "")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	var out statusResp
	if err := decodeStrictJSON(body, &out); err != nil {
		return nil, fmt.Errorf("%w: bad status JSON", ErrUnreachable)
	}
	out.QuotaBytes = clampNonNegative(out.QuotaBytes)
	out.UsedBytes = clampNonNegative(out.UsedBytes)
	if out.Lease != nil {
		out.Lease.DeviceLabel = SanitizeDeviceLabel(out.Lease.DeviceLabel)
	}
	return &out, nil
}

func (c *Client) Init(ctx context.Context, meta Meta, leaseID, deviceLabel string, manifestEnv []byte, blobs map[string][]byte) (*leaseResp, error) {
	b64Blobs := make(map[string]string, len(blobs))
	for id, raw := range blobs {
		b64Blobs[id] = base64.StdEncoding.EncodeToString(raw)
	}
	payload, err := json.Marshal(initReq{
		Meta:        meta,
		LeaseID:     leaseID,
		DeviceLabel: SanitizeDeviceLabel(deviceLabel),
		ManifestB64: base64.StdEncoding.EncodeToString(manifestEnv),
		Blobs:       b64Blobs,
	})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/init", leaseID, bytes.NewReader(payload), "application/json")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK && code != http.StatusCreated {
		return nil, mapHTTPError(code, body)
	}
	var out leaseResp
	if err := decodeStrictJSON(body, &out); err != nil {
		return nil, fmt.Errorf("%w: bad init response", ErrUnreachable)
	}
	out.QuotaBytes = clampNonNegative(out.QuotaBytes)
	out.UsedBytes = clampNonNegative(out.UsedBytes)
	return &out, nil
}

func (c *Client) AcquireLease(ctx context.Context, leaseID, deviceLabel string, force bool) (*leaseResp, error) {
	payload, err := json.Marshal(leaseReq{
		LeaseID:     leaseID,
		DeviceLabel: SanitizeDeviceLabel(deviceLabel),
		Force:       force,
	})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/lease", leaseID, bytes.NewReader(payload), "application/json")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	var out leaseResp
	if err := decodeStrictJSON(body, &out); err != nil {
		return nil, fmt.Errorf("%w: bad lease response", ErrUnreachable)
	}
	out.QuotaBytes = clampNonNegative(out.QuotaBytes)
	out.UsedBytes = clampNonNegative(out.UsedBytes)
	return &out, nil
}

func (c *Client) ReleaseLease(ctx context.Context, leaseID string) error {
	req, err := c.newRequest(ctx, http.MethodDelete, "/lease", leaseID, nil, "")
	if err != nil {
		return err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return err
	}
	if code != http.StatusOK && code != http.StatusNoContent {
		return mapHTTPError(code, body)
	}
	return nil
}

func (c *Client) FetchManifest(ctx context.Context, leaseID string) ([]byte, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/manifest", leaseID, nil, "")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, MaxManifestBytes+manifestHeaderSize+gcmTagSize)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	return body, nil
}

func (c *Client) FetchBlob(ctx context.Context, leaseID, blobID string) ([]byte, error) {
	if !ValidHexID(blobID) {
		return nil, ErrInvalidKey
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/objects/"+blobID, leaseID, nil, "")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, MaxObjectBytes+blobHeaderSize+gcmTagSize)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		return nil, ErrTampered // manifest referenced a blob the server lacks
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	return body, nil
}

func (c *Client) PutBlob(ctx context.Context, leaseID, blobID string, envelope []byte) error {
	if !ValidHexID(blobID) {
		return ErrInvalidKey
	}
	req, err := c.newRequest(ctx, http.MethodPut, "/objects/"+blobID, leaseID, bytes.NewReader(envelope), "application/octet-stream")
	if err != nil {
		return err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return err
	}
	if code != http.StatusOK && code != http.StatusCreated && code != http.StatusNoContent {
		return mapHTTPError(code, body)
	}
	return nil
}

func (c *Client) Commit(ctx context.Context, leaseID string, expectedSeq, newSeq uint64, manifestEnv []byte, inlineBlobs map[string][]byte, deleteBlobs, uploaded []string) (*commitResp, error) {
	b64Blobs := make(map[string]string, len(inlineBlobs))
	for id, raw := range inlineBlobs {
		b64Blobs[id] = base64.StdEncoding.EncodeToString(raw)
	}
	payload, err := json.Marshal(commitReq{
		ExpectedSeq: expectedSeq,
		NewSeq:      newSeq,
		ManifestB64: base64.StdEncoding.EncodeToString(manifestEnv),
		Blobs:       b64Blobs,
		DeleteBlobs: deleteBlobs, Uploaded: uploaded,
	})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/commit", leaseID, bytes.NewReader(payload), "application/json")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	var out commitResp
	if err := decodeStrictJSON(body, &out); err != nil {
		return nil, fmt.Errorf("%w: bad commit response", ErrUnreachable)
	}
	out.QuotaBytes = clampNonNegative(out.QuotaBytes)
	out.UsedBytes = clampNonNegative(out.UsedBytes)
	return &out, nil
}

func (c *Client) GC(ctx context.Context, leaseID string, seq uint64, keepBlobs []string) (*gcResp, error) {
	if keepBlobs == nil {
		keepBlobs = []string{}
	}
	payload, err := json.Marshal(gcReq{ExpectedSeq: seq, KeepBlobs: keepBlobs})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/gc", leaseID, bytes.NewReader(payload), "application/json")
	if err != nil {
		return nil, err
	}
	code, body, err := c.do(req, 64<<10)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		// Server does not implement optional /gc endpoint.
		return nil, nil
	}
	if code != http.StatusOK {
		return nil, mapHTTPError(code, body)
	}
	var out gcResp
	if err := decodeStrictJSON(body, &out); err != nil {
		return nil, fmt.Errorf("%w: bad gc response", ErrUnreachable)
	}
	out.QuotaBytes = clampNonNegative(out.QuotaBytes)
	out.UsedBytes = clampNonNegative(out.UsedBytes)
	return &out, nil
}

func isTransient(err error) bool {
	return errors.Is(err, ErrUnreachable) || errors.Is(err, ErrRateLimited)
}
