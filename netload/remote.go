package netload

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strings"
)

// RemoteNet delegates network authority to the process owning the profile.
type RemoteNet interface {
	Fetch(context.Context, *Request) (*Response, error)
	FetchStream(context.Context, *Request) (*Response, *Stream, error)
}

var ErrRemoteUnsupported = errors.New("netload: operation unavailable with remote networking")

type clientKey struct{}

func WithClient(ctx context.Context, id uint64) context.Context {
	return context.WithValue(ctx, clientKey{}, id)
}
func ClientFrom(ctx context.Context) uint64 { id, _ := ctx.Value(clientKey{}).(uint64); return id }
func remoteURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "file":
		return true
	}
	return false
}

// NewRemoteStream applies the same bounded reads as a local body.
func NewRemoteStream(body io.ReadCloser, limit int64, cancel func()) *Stream {
	if limit <= 0 || limit > 1<<30 {
		limit = 1 << 30
	}
	if body == nil {
		body = io.NopCloser(strings.NewReader(""))
	}
	s := newStream(body, nil, limit)
	s.cancel = cancel
	return s
}
