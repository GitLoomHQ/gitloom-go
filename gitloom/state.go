package gitloom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrStateNotFound is a key with no live row (404 state_not_found). A server
// without the state table, or with it off, answers any other 404, which is an
// *APIError and not this.
var ErrStateNotFound = errors.New("gitloom: no live state under that key")

// StateRow is one live state row.
type StateRow struct {
	Key       string          `json:"key"`
	Boundary  string          `json:"boundary"`
	Value     json.RawMessage `json:"value"`
	Version   int64           `json:"version"`
	UpdatedAt time.Time       `json:"updated_at"`
	// ExpiresAt hides the row from then on; nil never hides it.
	ExpiresAt *time.Time `json:"expires_at"`
	// PurgeAfter deletes the row from then on; nil keeps it.
	PurgeAfter *time.Time `json:"purge_after"`
}

// StateWrite is the body of a state write. ExpiresAt is sent as null when
// nil: the server requires the field and reads null as "never hidden".
type StateWrite struct {
	Boundary   string          `json:"boundary"`
	Value      json.RawMessage `json:"value"`
	ExpiresAt  *time.Time      `json:"expires_at"`
	PurgeAfter *time.Time      `json:"purge_after"`
}

// StateConflictError is a write refused because the row is not at the version
// given (409 conflict). Current is the live row, nil when there is none.
type StateConflictError struct {
	*APIError
	Current *StateRow
}

func (e *StateConflictError) Unwrap() error { return e.APIError }

// StateListOptions filter a state listing.
type StateListOptions struct {
	Namespace string
	Prefix    string
	// After is the Next of the previous page.
	After string
	// Limit is rows per page; the server's default is 100, its cap 1,000.
	Limit int
}

// StatePage is one page of a state listing. Follow Next until it is empty:
// a page may be short, or empty, when expired rows were skipped.
type StatePage struct {
	Items []StateRow `json:"items"`
	Next  string     `json:"next"`
}

// statePath escapes each segment of a key, keeping its slashes.
func statePath(key string) string {
	segs := strings.Split(key, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/v1/state/" + strings.Join(segs, "/")
}

// PutState creates a key (ifVersion 0) or replaces the live row at ifVersion,
// in the client's namespace. A stale version is a *StateConflictError.
func (c *Client) PutState(ctx context.Context, key string, ifVersion int64, w StateWrite) (*StateRow, error) {
	q := url.Values{"namespace": {c.namespace}, "if_version": {strconv.FormatInt(ifVersion, 10)}}
	var out StateRow
	err := c.request(ctx, "PUT", statePath(key)+"?"+q.Encode(), w, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusConflict && ae.Code == "conflict" {
		var b struct {
			Current *StateRow `json:"current"`
		}
		_ = json.Unmarshal(ae.body, &b)
		return nil, &StateConflictError{APIError: ae, Current: b.Current}
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetState reads one live row, consistently, in the client's namespace. A
// missing or expired key is ErrStateNotFound.
func (c *Client) GetState(ctx context.Context, key string) (*StateRow, error) {
	q := url.Values{"namespace": {c.namespace}}
	var out StateRow
	err := c.request(ctx, "GET", statePath(key)+"?"+q.Encode(), nil, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound && ae.Code == "state_not_found" {
		return nil, ErrStateNotFound
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListState lists one page of live rows in key order.
func (c *Client) ListState(ctx context.Context, opts *StateListOptions) (*StatePage, error) {
	o := StateListOptions{}
	if opts != nil {
		o = *opts
	}
	if o.Namespace == "" {
		o.Namespace = c.namespace
	}
	q := url.Values{"namespace": {o.Namespace}}
	if o.Prefix != "" {
		q.Set("prefix", o.Prefix)
	}
	if o.After != "" {
		q.Set("after", o.After)
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	var out StatePage
	if err := c.request(ctx, "GET", "/v1/state?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
