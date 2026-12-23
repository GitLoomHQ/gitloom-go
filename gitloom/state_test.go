package gitloom

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func stateServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New("gl_test_key", WithBaseURL(srv.URL), WithNamespace("ns1"))
}

func TestPutStateSendsVersionAndBody(t *testing.T) {
	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	c := stateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.EscapedPath() != "/v1/state/b1/work/a%20b" ||
			r.URL.Query().Get("if_version") != "0" || r.URL.Query().Get("namespace") != "ns1" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		raw, _ := io.ReadAll(r.Body)
		var b map[string]json.RawMessage
		_ = json.Unmarshal(raw, &b)
		if string(b["boundary"]) != `"b1"` || string(b["expires_at"]) != `"2027-01-02T03:04:05Z"` ||
			string(b["purge_after"]) != "null" || string(b["value"]) != `{"n":1}` {
			t.Errorf("body %s", raw)
		}
		_, _ = io.WriteString(w, `{"key":"b1/work/a b","boundary":"b1","value":{"n":1},"version":1,"updated_at":"2027-01-01T00:00:00Z","expires_at":"2027-01-02T03:04:05Z","purge_after":null}`)
	})
	row, err := c.PutState(context.Background(), "b1/work/a b", 0, StateWrite{
		Boundary: "b1", Value: json.RawMessage(`{"n":1}`), ExpiresAt: &exp})
	if err != nil || row.Version != 1 || row.ExpiresAt == nil || !row.ExpiresAt.Equal(exp) || row.PurgeAfter != nil {
		t.Fatalf("%+v %v", row, err)
	}
}

func TestPutStateConflictCarriesTheCurrentRow(t *testing.T) {
	c := stateServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"code":"conflict","message":"stale"},"current":{"key":"b1/k/1","boundary":"b1","value":{},"version":4,"updated_at":"2027-01-01T00:00:00Z","expires_at":null,"purge_after":null}}`)
	})
	_, err := c.PutState(context.Background(), "b1/k/1", 2, StateWrite{Boundary: "b1", Value: json.RawMessage(`{}`)})
	var ce *StateConflictError
	if !errors.As(err, &ce) || ce.Current == nil || ce.Current.Version != 4 || ce.Code != "conflict" {
		t.Fatalf("%#v", err)
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 409 {
		t.Fatalf("not an APIError: %v", err)
	}
}

func TestGetStateMissingIsNotFoundAndOffIsAnError(t *testing.T) {
	code := "state_not_found"
	c := stateServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"`+code+`","message":"x"}}`)
	})
	row, err := c.GetState(context.Background(), "b1/k/1")
	if row != nil || !errors.Is(err, ErrStateNotFound) {
		t.Fatalf("%v %v", row, err)
	}
	code = "not_found"
	if _, err := c.GetState(context.Background(), "b1/k/1"); errors.Is(err, ErrStateNotFound) || err == nil {
		t.Fatalf("an older server read as a missing key: %v", err)
	}
}

func TestListStatePages(t *testing.T) {
	c := stateServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/state" || q.Get("prefix") != "b1/" || q.Get("after") != "b1/k/1" || q.Get("limit") != "2" {
			t.Errorf("request %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"items":[{"key":"b1/k/2","boundary":"b1","value":{},"version":1,"updated_at":"2027-01-01T00:00:00Z","expires_at":null,"purge_after":null}],"next":""}`)
	})
	page, err := c.ListState(context.Background(), &StateListOptions{Prefix: "b1/", After: "b1/k/1", Limit: 2})
	if err != nil || len(page.Items) != 1 || page.Items[0].Key != "b1/k/2" || page.Next != "" {
		t.Fatalf("%+v %v", page, err)
	}
}

// An empty listing sends no prefix and no cursor, which the server reads as
// the whole namespace; a client without a namespace sends the default's empty
// name, "default".
func TestListStateWithoutPrefixSendsNone(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		_, _ = io.WriteString(w, `{"items":[],"next":""}`)
	}))
	t.Cleanup(srv.Close)
	c := New("gl_test_key", WithBaseURL(srv.URL))
	page, err := c.ListState(context.Background(), nil)
	if err != nil || len(page.Items) != 0 || page.Next != "" || got != "namespace=default" {
		t.Fatalf("%q %+v %v", got, page, err)
	}
	c = New("gl_test_key", WithBaseURL(srv.URL), WithNamespace("ns1"))
	if _, err := c.ListState(context.Background(), &StateListOptions{After: "b1/k/1"}); err != nil || got != "after=b1%2Fk%2F1&namespace=ns1" {
		t.Fatalf("%q %v", got, err)
	}
}
